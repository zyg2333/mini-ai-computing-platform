import { QueryClient } from "@tanstack/react-query";
import { act, cleanup, render, screen, within } from "@testing-library/react";
import { ConfigProvider } from "antd";
import { afterEach, beforeEach, vi } from "vitest";
import { createApiClient } from "./api/client";
import type { components } from "./api/schema";
import App from "./App";
import "./styles/global.css";

type SystemInfo = components["schemas"]["SystemInfo"];

/** 从固定的本地时间开始，短步推进以等待请求结果渲染。 */
export function startPollingClock() {
  vi.useFakeTimers({ now: new Date(2026, 0, 1, 9, 5, 3) });
  return (ms = 50) => act(() => vi.advanceTimersByTimeAsync(ms));
}

/** 模拟请求等待 respond() 后才返回。 */
export function deferResponse<T = void>() {
  let respond!: (value: T) => void;
  const pending = new Promise<T>((resolve) => {
    respond = resolve;
  });
  return { pending, respond };
}

export function overviewValue(label: string) {
  const overview = within(screen.getByRole("region", { name: "概览" }));
  return overview.getByText(label).nextElementSibling!;
}

/**
 * 元素所在的区块是否在标题旁标为“已过时”。区块是概览中的一项、页面主体的
 * 一个区块或任务详情抽屉，各自独立刷新，只有刷新失败的那一块标为过时。
 */
export function isStale(element: Element) {
  const block = element.closest<HTMLElement>(
    'dl > div, main > section, [role="dialog"]',
  );
  // 找不到区块时报错，避免“未过时”的断言因结构变化而空过。
  if (!block) throw new Error("元素不在任何独立刷新的区块中");
  return within(block).queryAllByText("已过时").length > 0;
}

/**
 * 包含给定文字的任务行，例如“A · ID 前 8 位”或某个状态。
 * 不按行的可访问名称查找：那要计算整行的文字，在 jsdom 中很慢。
 */
export function taskRow(text: string) {
  return within(screen.getByText(text).closest("tr")!);
}

/** 节点占用中名为 `name` 的节点卡片。 */
export function nodeCard(name: string) {
  const panel = within(screen.getByRole("region", { name: "节点占用" }));
  return panel.getByRole("article", {
    name: (heading) => heading.startsWith(`${name} · `),
  });
}

export function systemInfo(overrides: Partial<SystemInfo> = {}): SystemInfo {
  return {
    version: "dev",
    schemaVersion: 0,
    mode: "sim",
    queuePolicy: "runnable-first",
    placement: "best-fit",
    ...overrides,
  };
}

// jsdom 没有布局引擎，Ant Design 的表格和表单会订阅尺寸与媒体查询。
beforeEach(() => {
  // 表格测量滚动条时会读取 jsdom 不支持的伪元素样式。
  const getStyle = window.getComputedStyle.bind(window);
  vi.stubGlobal(
    "getComputedStyle",
    (element: Element, pseudo?: string | null) =>
      getStyle(element, pseudo === "::-webkit-scrollbar" ? null : pseudo),
  );
  vi.stubGlobal(
    "ResizeObserver",
    class {
      observe() {}
      unobserve() {}
      disconnect() {}
    },
  );
  vi.stubGlobal("matchMedia", () =>
    Object.assign(new EventTarget(), { matches: false }),
  );
});

afterEach(() => {
  cleanup();
  vi.useRealTimers();
  vi.unstubAllGlobals();
});

type Fetch = (request: Request) => Promise<Response>;

// 模拟真实 fetch 持有进行中的 Request。Request 只通过弱引用跟随调用方
// 的 signal，不持有它会导致垃圾回收后收不到超时中止事件。
export function unresponsiveFetch(): Fetch {
  const inFlight: Request[] = [];
  return (request) => {
    inFlight.push(request);
    return new Promise((_, reject) => {
      request.signal.addEventListener("abort", () =>
        reject(request.signal.reason),
      );
    });
  };
}

export const emptyList: components["schemas"]["TaskList"] = {
  items: [],
  total: 0,
  page: 1,
  pageSize: 20,
  statusCounts: {
    QUEUED: 0,
    RUNNING: 0,
    COMPLETED: 0,
    CANCELED: 0,
    CANCELING: 0,
    FAILED: 0,
  },
};

/** 只含给定任务的第 1 页，计数按这些任务统计。 */
export function taskPage(
  ...items: components["schemas"]["Task"][]
): components["schemas"]["TaskList"] {
  const statusCounts = { ...emptyList.statusCounts };
  for (const task of items) statusCounts[task.status]++;
  return { ...emptyList, items, total: items.length, statusCounts };
}

/** 按请求筛选、分页，任务顺序由用例给定，计数覆盖所有状态。 */
export function queryTaskPage(
  params: URLSearchParams,
  tasks: components["schemas"]["Task"][],
): components["schemas"]["TaskList"] {
  const statuses = params.getAll("status");
  const matches = statuses.length
    ? tasks.filter((task) => statuses.includes(task.status))
    : tasks;
  const page = Number(params.get("page") ?? 1);
  const pageSize = Number(params.get("pageSize") ?? emptyList.pageSize);
  const start = (page - 1) * pageSize;
  return {
    ...taskPage(...tasks),
    page,
    pageSize,
    total: matches.length,
    items: matches.slice(start, start + pageSize),
  };
}

type SlotCluster = components["schemas"]["SlotCluster"];

/** 按 `名称:容量` 生成全部空闲的节点占用。 */
export function freeCluster(...nodes: [string, number][]): SlotCluster {
  const capacity = nodes.reduce((sum, [, n]) => sum + n, 0);
  return {
    totalCapacity: capacity,
    totalFree: capacity,
    maxNodeFree: Math.max(...nodes.map(([, n]) => n)),
    nodes: nodes.map(([name, n]) => ({
      name,
      capacity: n,
      free: n,
      slots: Array.from({ length: n }, (_, index) => ({
        index,
        taskId: null,
        taskName: null,
      })),
    })),
  };
}

type QuotaCluster = components["schemas"]["QuotaCluster"];
type ObservedNode = components["schemas"]["ObservedNode"];

/** 按 `名称:可分配量:Ready` 生成 Kubernetes 模式的资源视图，合格与否按规则推出。 */
export function quotaCluster(
  nodes: [string, number, boolean][],
  {
    admitted = 0,
    // 本地时间，与 startPollingClock 同一天。
    observedAt = new Date(2026, 0, 1, 9, 4, 58).toISOString(),
  } = {},
): QuotaCluster {
  const observed: ObservedNode[] = nodes.map(([name, gpus, ready]) => ({
    name,
    ready,
    eligible: ready && gpus > 0,
    allocatableGpus: gpus,
  }));
  const eligible = observed.filter((node) => node.eligible);
  const total = eligible.reduce((sum, node) => sum + node.allocatableGpus, 0);
  return {
    totalAllocatable: total,
    admitted,
    remaining: Math.max(total - admitted, 0),
    maxNodeAllocatable: Math.max(0, ...eligible.map((n) => n.allocatableGpus)),
    observedAt,
    nodes: observed,
  };
}

/** 把 `nodeName` 上的 `slots` 交给 `task`，并重新计算空闲量。 */
export function occupy(
  cluster: SlotCluster,
  nodeName: string,
  slots: number[],
  task: { id: string; name: string },
): SlotCluster {
  const nodes = cluster.nodes.map((node) => {
    if (node.name !== nodeName) return node;
    const taken = node.slots.map((slot) =>
      slots.includes(slot.index)
        ? { ...slot, taskId: task.id, taskName: task.name }
        : slot,
    );
    const free = taken.filter((slot) => !slot.taskId).length;
    return { ...node, slots: taken, free };
  });
  const totalFree = nodes.reduce((sum, node) => sum + node.free, 0);
  const maxNodeFree = Math.max(...nodes.map((node) => node.free));
  return { ...cluster, nodes, totalFree, maxNodeFree };
}

// jsdom 29 计算表格深处的按钮样式时，会反复沿祖先链解析图标字号的
// inherit。用等价的 1em 避免按角色查询按钮时超时。
const testTheme = {
  components: {
    Button: {
      onlyIconSize: "1em",
      onlyIconSizeSM: "1em",
      onlyIconSizeLG: "1em",
    },
  },
};

export function renderApp({
  system,
  tasks,
  cluster,
}: {
  system?: Fetch;
  tasks?: Fetch;
  cluster?: Fetch;
}) {
  // 按发出顺序记录任务和节点占用的请求，格式为“方法 路径”。
  // 系统信息独立轮询，不计入。
  const requests: string[] = [];
  const api = createApiClient(async (request) => {
    const path = new URL(request.url).pathname;
    if (path !== "/api/system") requests.push(`${request.method} ${path}`);
    if (tasks && path.startsWith("/api/tasks/")) return tasks(request);
    switch (path) {
      case "/api/system":
        return system ? system(request) : Response.json(systemInfo());
      case "/api/tasks":
        if (tasks) return tasks(request);
        if (request.method === "GET") return Response.json(emptyList);
        break;
      case "/api/cluster":
        if (cluster) return cluster(request);
        return Response.json(freeCluster(["node-a", 4], ["node-b", 2]));
    }
    return Response.json(
      { code: "NOT_FOUND", message: "Not Found" },
      { status: 404 },
    );
  });
  const queryClient = new QueryClient({
    defaultOptions: { queries: { retry: false } },
  });
  render(
    <ConfigProvider theme={testTheme}>
      <App api={api} queryClient={queryClient} />
    </ConfigProvider>,
  );
  return { requests };
}
