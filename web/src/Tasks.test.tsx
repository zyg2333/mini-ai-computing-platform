import {
  act,
  fireEvent,
  screen,
  waitFor,
  within,
} from "@testing-library/react";
import { expect, test, vi } from "vitest";
import type { components } from "./api/schema";
import {
  deferResponse,
  emptyList,
  freeCluster,
  isDimmed,
  occupy,
  overviewValue,
  queryTaskPage,
  renderApp,
  startPollingClock,
  taskPage,
  taskRow,
  unresponsiveFetch,
} from "./testApp";

type Task = components["schemas"]["Task"];
type TaskList = components["schemas"]["TaskList"];

const running: Task = {
  id: "d4e5f6a7-8910-4000-8000-000000000001",
  name: "train-v1",
  requestedGpus: 4,
  status: "RUNNING",
  submittedAt: "2026-01-01T10:00:00Z",
  admittedAt: "2026-01-01T10:00:00Z",
  endedAt: null,
  execution: null,
  placement: { nodeName: "node-a", slots: [0, 1, 2, 3] },
  queueReason: null,
  waitSeconds: 0,
};
const queued: Task = {
  ...running,
  id: "b0123456-8910-4000-8000-000000000002",
  name: "X",
  status: "QUEUED",
  admittedAt: null,
  placement: null,
  queueReason: { kind: "INSUFFICIENT_TOTAL", totalFree: 0, maxNodeFree: null },
};

test("任务表格显示结构化的排队原因、位置、等待时长和本地时间，概览取全量计数", async () => {
  const fragmented: Task = {
    ...queued,
    queueReason: { kind: "FRAGMENTED", totalFree: 4, maxNodeFree: 2 },
    waitSeconds: 3661,
  };
  const scattered: Task = {
    ...running,
    requestedGpus: 2,
    placement: { nodeName: "node-c", slots: [0, 2] },
    admittedAt: "2026-01-01T10:01:05Z",
    waitSeconds: 65,
  };
  const history = Array.from({ length: 18 }, (_, index) => ({
    ...running,
    name: "past",
    id: `00000000-0000-4000-8000-0000000000${10 + index}`,
    status: "COMPLETED" as const,
    endedAt: running.submittedAt,
    placement: null,
  }));
  const page: TaskList = {
    items: [fragmented, scattered, ...history],
    total: 23,
    page: 1,
    pageSize: 20,
    statusCounts: {
      ...emptyList.statusCounts,
      QUEUED: 2,
      RUNNING: 3,
      COMPLETED: 18,
    },
  };
  renderApp({ tasks: async () => Response.json(page) });
  const table = within(screen.getByRole("region", { name: "任务" }));
  await table.findByText("X · b0123456");
  const row = taskRow("X · b0123456");
  expect(table.getAllByRole("columnheader").map((h) => h.textContent)).toEqual([
    "任务",
    "GPU",
    "状态",
    "位置或排队原因",
    "等待",
    "提交时间",
    "操作",
  ]);
  expect(
    row.getByText("资源碎片，全局空闲 4 个，单节点最多空闲 2 个"),
  ).toBeTruthy();
  expect(row.getByText("QUEUED")).toBeTruthy();
  expect(row.getByText("4")).toBeTruthy();
  expect(row.getByText("1时1分1秒")).toBeTruthy();
  expect(
    row.getByText(new Date("2026-01-01T10:00:00Z").toLocaleString()),
  ).toBeTruthy();
  const second = taskRow("train-v1 · d4e5f6a7");
  expect(second.getByText("node-c 槽位 0、2")).toBeTruthy();
  expect(second.getByText("1分5秒")).toBeTruthy();
  expect(overviewValue("运行").textContent).toBe("3");
  expect(overviewValue("排队").textContent).toBe("2");
});

function statusFilterByName(table: ReturnType<typeof within>) {
  // 限定查询范围，避免 jsdom 每次都计算各任务行中所有按钮的可访问名称。
  const group = within(table.getByRole("group", { name: "按状态筛选" }));
  return (name: string) => group.getByRole("button", { name });
}

test("状态按钮显示全量计数，单选后只请求该状态，选择全部清除筛选", async () => {
  const completed: Task = {
    ...running,
    id: "c0123456-8910-4000-8000-000000000003",
    name: "C",
    status: "COMPLETED",
    placement: null,
    endedAt: running.admittedAt,
  };
  const filters: string[][] = [];
  renderApp({
    tasks: async (request) => {
      const params = new URL(request.url).searchParams;
      filters.push(params.getAll("status"));
      return Response.json(queryTaskPage(params, [queued, running, completed]));
    },
  });
  const table = within(screen.getByRole("region", { name: "任务" }));
  await table.findByText("X · b0123456");
  const filter = statusFilterByName(table);
  expect(filter("全部 3").getAttribute("aria-pressed")).toBe("true");
  expect(filter("已完成 1")).toBeTruthy();
  expect(filter("已取消 0")).toBeTruthy();
  fireEvent.click(filter("排队 1"));
  await waitFor(() => expect(table.queryByText("RUNNING")).toBeNull());
  expect(table.getByText("X · b0123456")).toBeTruthy();
  expect(filter("排队 1").getAttribute("aria-pressed")).toBe("true");
  fireEvent.click(filter("运行 1"));
  await table.findByText("train-v1 · d4e5f6a7");
  expect(table.queryByText("QUEUED")).toBeNull();
  fireEvent.click(filter("全部 3"));
  await waitFor(() =>
    expect(filters).toEqual([[], ["QUEUED"], ["RUNNING"], []]),
  );
  await table.findByText("COMPLETED");
});

test("点击列标题按提交顺序、GPU 或等待时长排序，再次点击切换方向", async () => {
  const sorts: [string | null, string | null][] = [];
  renderApp({
    tasks: async (request) => {
      const params = new URL(request.url).searchParams;
      sorts.push([params.get("sort"), params.get("order")]);
      return Response.json(taskPage(running));
    },
  });
  const table = within(screen.getByRole("region", { name: "任务" }));
  await table.findByText("RUNNING");
  const header = (name: string) => table.getByRole("columnheader", { name });
  expect(header("提交时间").getAttribute("aria-sort")).toBe("descending");
  for (const [title, sort, order] of [
    ["提交时间", "submitted", "asc"],
    ["GPU", "requestedGpus", "desc"],
    ["GPU", "requestedGpus", "asc"],
    ["等待", "waitSeconds", "desc"],
  ]) {
    fireEvent.click(header(title));
    await waitFor(() => expect(sorts.at(-1)).toEqual([sort, order]));
    await waitFor(() =>
      expect(header(title).getAttribute("aria-sort")).toBe(
        order === "asc" ? "ascending" : "descending",
      ),
    );
    expect(table.getByText("RUNNING")).toBeTruthy();
  }
});

function numberedTasks(task: Task, count: number) {
  return Array.from({ length: count }, (_, i) => ({
    ...task,
    name: `T${i + 1}`,
    id: `00000000-0000-4000-8000-${String(i + 1).padStart(12, "0")}`,
  }));
}

test("两次轮询更新等待时长，不打断名称输入、焦点、详情、筛选、排序和分页", async () => {
  const advance = startPollingClock();
  const queue = numberedTasks(queued, 21);
  const target = queue[20];
  const lists: URLSearchParams[] = [];
  let waitSeconds = 0;
  renderApp({
    cluster: async () =>
      Response.json(
        occupy(freeCluster(["node-a", 4]), "node-a", [0, 1, 2, 3], running),
      ),
    tasks: async (request) => {
      const { pathname, searchParams } = new URL(request.url);
      if (pathname === `/api/tasks/${target.id}`) {
        return Response.json({
          ...target,
          waitSeconds,
          events: [
            {
              kind: "SUBMITTED",
              occurredAt: target.submittedAt,
              details: {
                name: target.name,
                requestedGpus: target.requestedGpus,
              },
            },
          ],
        } satisfies components["schemas"]["TaskDetail"]);
      }
      lists.push(searchParams);
      const items = [
        running,
        ...queue.map((task) => ({ ...task, waitSeconds })),
      ];
      if (searchParams.get("sort") === "submitted") items.reverse();
      return Response.json(queryTaskPage(searchParams, items));
    },
  });
  await advance();
  const table = within(screen.getByRole("region", { name: "任务" }));
  fireEvent.click(table.getByText("排队 21"));
  await advance();
  const gpu = () => table.getByRole("columnheader", { name: "GPU" });
  fireEvent.click(gpu());
  await advance();
  fireEvent.click(table.getByLabelText("页 2"));
  await advance();
  fireEvent.click(table.getByText("T21 · 00000000"));
  await advance();
  const name = screen.getByLabelText<HTMLInputElement>("名称");
  name.focus();
  fireEvent.change(name, { target: { value: "train-" } });
  const drawer = screen.getByRole("dialog", { name: "T21" });
  expect(within(drawer).getByText("等待 0秒")).toBeTruthy();

  for (const seconds of [5, 10]) {
    const before = lists.length;
    waitSeconds = seconds;
    await advance(5000);
    expect(
      lists.slice(before).map((params) => Object.fromEntries(params)),
    ).toEqual([
      {
        page: "2",
        pageSize: "20",
        sort: "requestedGpus",
        order: "desc",
        status: "QUEUED",
      },
    ]);
    expect(name.value).toBe("train-");
    expect(document.activeElement).toBe(name);
    expect(screen.getByRole("dialog", { name: "T21" })).toBe(drawer);
    expect(within(drawer).getByText(`等待 ${seconds}秒`)).toBeTruthy();
    expect(
      table.getByRole("button", { name: "排队 21", pressed: true }),
    ).toBeTruthy();
    expect(gpu().getAttribute("aria-sort")).toBe("descending");
    expect(
      table.getByRole("button", { name: "页 2", current: "page" }),
    ).toBeTruthy();
    expect(taskRow("T21 · 00000000").getByText(`${seconds}秒`)).toBeTruthy();
  }
});

test("翻页期间和失败后保留上一页及计数，重新加载请求目标页", async () => {
  vi.useFakeTimers({ toFake: ["Date"] });
  vi.setSystemTime(new Date(2026, 0, 1, 9, 5, 3));
  const tasks = numberedTasks(queued, 25).reverse();
  const pages: string[] = [];
  const { pending, respond } = deferResponse<Response>();
  renderApp({
    tasks: async (request) => {
      const params = new URL(request.url).searchParams;
      pages.push(params.get("page") ?? "1");
      if (pages.length === 2) return pending;
      return Response.json(queryTaskPage(params, tasks));
    },
  });
  const table = within(screen.getByRole("region", { name: "任务" }));
  const count = overviewValue("排队");
  const second = await table.findByLabelText("页 2");
  vi.setSystemTime(new Date(2026, 0, 1, 9, 6, 0));
  fireEvent.click(second);
  await waitFor(() => expect(pages).toEqual(["1", "2"]));
  function expectFirstPage() {
    expect(count.textContent).toBe("25");
    expect(table.getByText("T25 · 00000000")).toBeTruthy();
    expect(table.getByText("排队 25")).toBeTruthy();
    expect(table.getByLabelText("页 2")).toBeTruthy();
    expect(table.getByLabelText("页 1").getAttribute("aria-current")).toBe(
      "page",
    );
  }
  expectFirstPage();
  respond(
    Response.json(
      { code: "INTERNAL", message: "Internal Server Error" },
      { status: 500 },
    ),
  );
  await table.findByText("未能更新，以下为 09:05:03 的数据");
  expectFirstPage();
  expect(Number(getComputedStyle(count).opacity || "1")).toBeLessThan(1);
  fireEvent.click(table.getByText("重新加载"));
  await table.findByText("T5 · 00000000");
  expect(table.queryByRole("alert")).toBeNull();
  expect(table.getByLabelText("页 2").getAttribute("aria-current")).toBe(
    "page",
  );
  expect(Number(getComputedStyle(count).opacity || "1")).toBe(1);
  expect(pages).toEqual(["1", "2", "2"]);
});

test("翻页失败后保持上一页的过时提示，直到下一轮查询成功才显示目标页", async () => {
  const advance = startPollingClock();
  const tasks = numberedTasks(queued, 21).reverse();
  const pages: number[] = [];
  const { pending, respond } = deferResponse();
  renderApp({
    tasks: async (request) => {
      const page = queryTaskPage(new URL(request.url).searchParams, tasks);
      pages.push(page.page);
      if (pages.length === 2) throw new TypeError("Failed to fetch");
      if (pages.length === 3) await pending;
      return Response.json(page);
    },
  });
  await advance(1000);
  const table = within(screen.getByRole("region", { name: "任务" }));
  const count = overviewValue("排队");
  fireEvent.click(table.getByLabelText("页 2"));
  await advance();
  function expectStalePage() {
    expect(table.getByText("未能更新，以下为 09:05:03 的数据")).toBeTruthy();
    expect(isDimmed(table.getByText("T21 · 00000000"))).toBe(true);
    expect(isDimmed(table.getByText("排队 21"))).toBe(true);
    expect(isDimmed(count)).toBe(true);
    expect(table.getByLabelText("页 1").getAttribute("aria-current")).toBe(
      "page",
    );
  }
  expectStalePage();
  await advance(5000);
  expect(pages).toEqual([1, 2, 2]);
  expectStalePage();
  respond();
  await advance();
  expect(table.queryByRole("alert")).toBeNull();
  expect(table.getByText("更新于 09:05:09")).toBeTruthy();
  expect(table.getByLabelText("页 2").getAttribute("aria-current")).toBe(
    "page",
  );
  expect(isDimmed(table.getByText("T1 · 00000000"))).toBe(false);
  expect(isDimmed(count)).toBe(false);
});

test("轮询失败后切换筛选，新筛选成功前旧行和计数仍标为过时", async () => {
  const advance = startPollingClock();
  const { pending, respond } = deferResponse();
  let available = true;
  renderApp({
    tasks: async (request) => {
      if (!available) throw new TypeError("Failed to fetch");
      const params = new URL(request.url).searchParams;
      if (params.has("status")) await pending;
      return Response.json(queryTaskPage(params, [queued, running]));
    },
  });
  await advance();
  const table = within(screen.getByRole("region", { name: "任务" }));
  available = false;
  await advance(5000);
  expect(table.getByText("未能更新，以下为 09:05:03 的数据")).toBeTruthy();

  available = true;
  fireEvent.click(table.getByText("排队 1"));
  await advance();
  expect(table.getByText("未能更新，以下为 09:05:03 的数据")).toBeTruthy();
  expect(isDimmed(table.getByText("RUNNING"))).toBe(true);
  expect(isDimmed(table.getByText("排队 1"))).toBe(true);
  expect(isDimmed(overviewValue("运行"))).toBe(true);

  respond();
  await advance();
  expect(table.queryByRole("alert")).toBeNull();
  expect(table.queryByText("RUNNING")).toBeNull();
  expect(isDimmed(table.getByText("QUEUED"))).toBe(false);
  expect(isDimmed(overviewValue("运行"))).toBe(false);
});

test.each(["首次加载", "轮询"])(
  "筛选页%s失败，重新进入时等待新响应再更新过时标记",
  async (failure) => {
    const advance = startPollingClock();
    const { pending, respond } = deferResponse();
    const failAt = failure === "首次加载" ? 1 : 2;
    let attempts = 0;
    renderApp({
      tasks: async (request) => {
        const params = new URL(request.url).searchParams;
        if (params.has("status")) {
          if (++attempts === failAt) throw new TypeError("Failed to fetch");
          if (attempts > failAt) await pending;
        }
        return Response.json(queryTaskPage(params, [queued, running]));
      },
    });
    await advance();
    const table = within(screen.getByRole("region", { name: "任务" }));
    fireEvent.click(table.getByText("排队 1"));
    await advance();
    if (failure === "轮询") await advance(5000);
    expect(table.getByText(/未能更新/)).toBeTruthy();
    fireEvent.click(table.getByText("全部 2"));
    await advance();
    const updated = table.getByText(/更新于/).textContent;

    fireEvent.click(table.getByText("排队 1"));
    await advance(1000);
    expect(attempts).toBe(failAt + 1);
    expect(table.queryByRole("alert")).toBeNull();
    expect(table.getByText(/更新于/).textContent).toBe(updated);
    expect(isDimmed(table.getByText("排队 1"))).toBe(false);
    expect(isDimmed(overviewValue("运行"))).toBe(false);
    expect(table.getByText("RUNNING")).toBeTruthy();
    respond();
    await advance();
    expect(table.queryByText("RUNNING")).toBeNull();
    expect(table.getByText("QUEUED")).toBeTruthy();
  },
);

test("切换筛选失败后保留原筛选，重选目标可恢复，排序失败也不改动已显示的条件", async () => {
  const requests: string[] = [];
  renderApp({
    tasks: async (request) => {
      const params = new URL(request.url).searchParams;
      requests.push(`${params.get("status") ?? "ALL"} ${params.get("sort")}`);
      if (requests.length === 2 || requests.length === 4) {
        throw new TypeError("Failed to fetch");
      }
      return Response.json(queryTaskPage(params, [queued, running]));
    },
  });
  const table = within(screen.getByRole("region", { name: "任务" }));
  await table.findByText("RUNNING");
  const filter = statusFilterByName(table);
  fireEvent.click(filter("排队 1"));
  await table.findByText(/未能更新/);
  expect(filter("全部 2").getAttribute("aria-pressed")).toBe("true");
  expect(table.getByText("RUNNING")).toBeTruthy();
  fireEvent.click(filter("排队 1"));
  await waitFor(() => expect(requests).toHaveLength(3));
  await waitFor(() => expect(table.queryByText("RUNNING")).toBeNull());
  expect(filter("排队 1").getAttribute("aria-pressed")).toBe("true");
  fireEvent.click(table.getByRole("columnheader", { name: "GPU" }));
  await table.findByText(/未能更新/);
  expect(table.getByText("QUEUED")).toBeTruthy();
  expect(
    table
      .getByRole("columnheader", { name: "提交时间" })
      .getAttribute("aria-sort"),
  ).toBe("descending");
  fireEvent.click(table.getByText("重新加载"));
  await waitFor(() =>
    expect(
      table
        .getByRole("columnheader", { name: "GPU" })
        .getAttribute("aria-sort"),
    ).toBe("descending"),
  );
  expect(requests).toEqual([
    "ALL submitted",
    "QUEUED submitted",
    "QUEUED submitted",
    "QUEUED requestedGpus",
    "QUEUED requestedGpus",
  ]);
});

test("排队任务从 41 项降到 21 项，第 3 页为空时自动请求第 2 页", async () => {
  const tasks = numberedTasks(queued, 41);
  let canceled = 0;
  const pages: number[] = [];
  renderApp({
    tasks: async (request) => {
      const params = new URL(request.url).searchParams;
      const current = tasks.map((task, index): Task =>
        index < canceled
          ? {
              ...task,
              status: "CANCELED",
              endedAt: task.submittedAt,
              queueReason: null,
            }
          : task,
      );
      const page = queryTaskPage(params, [...current.reverse(), running]);
      if (params.get("status") === "QUEUED") pages.push(page.page);
      return Response.json(page);
    },
  });
  const table = within(screen.getByRole("region", { name: "任务" }));
  fireEvent.click(await table.findByRole("button", { name: "排队 41" }));
  const third = await table.findByRole("button", { name: "页 3" });
  canceled = 20;
  fireEvent.click(third);
  await table.findByText("T21 · 00000000");
  expect(
    table.getByRole("button", { name: "页 2", current: "page" }),
  ).toBeTruthy();
  expect(table.queryByRole("button", { name: "页 3" })).toBeNull();
  expect(pages).toEqual([1, 3, 2]);
});

function fillTask(name: string, gpuCount: string) {
  const form = within(screen.getByRole("region", { name: "提交任务" }));
  const nameInput = form.getByLabelText<HTMLInputElement>("名称");
  const gpus = form.getByLabelText<HTMLInputElement>("申请 GPU 数");
  const button = form.getByRole<HTMLButtonElement>("button", { name: "提交" });
  fireEvent.change(nameInput, { target: { value: name } });
  fireEvent.change(gpus, { target: { value: gpuCount } });
  return { form, nameInput, gpus, button };
}

test("提交任务后仍按原状态、排序和页码刷新，不插入筛选之外的新任务", async () => {
  const history = numberedTasks(
    {
      ...running,
      status: "COMPLETED",
      endedAt: running.admittedAt,
      placement: null,
    },
    21,
  );
  let submitted = false;
  const refreshed: URLSearchParams[] = [];
  renderApp({
    tasks: async (request) => {
      if (request.method === "POST") {
        submitted = true;
        return Response.json(running, { status: 201 });
      }
      const params = new URL(request.url).searchParams;
      if (submitted) refreshed.push(params);
      const tasks = submitted ? [...history, running] : history;
      const items =
        params.get("sort") === "requestedGpus" ? tasks : tasks.toReversed();
      return Response.json(queryTaskPage(params, items));
    },
  });
  const table = within(screen.getByRole("region", { name: "任务" }));
  fireEvent.click(await table.findByRole("button", { name: "已完成 21" }));
  await table.findByText("T21 · 00000000");
  fireEvent.click(table.getByRole("columnheader", { name: "GPU" }));
  fireEvent.click(await table.findByRole("button", { name: "页 2" }));
  await table.findByText("T21 · 00000000");
  fireEvent.click(fillTask("train-v1", "4").button);
  await table.findByRole("button", { name: "运行 1" });
  expect(refreshed.map((params) => Object.fromEntries(params))).toEqual([
    {
      page: "2",
      pageSize: "20",
      sort: "requestedGpus",
      order: "desc",
      status: "COMPLETED",
    },
  ]);
  expect(table.getByText("T21 · 00000000")).toBeTruthy();
  expect(table.queryByText("train-v1 · d4e5f6a7")).toBeNull();
});

test.each([
  [running, "已放行 train-v1 到 node-a 槽位 0–3", "success"],
  [queued, "已排队：总量不足，全局空闲 0 个", "info"],
] as const)(
  "提交 $status 后按结果提示并重新获取列表 %#",
  async (task, message, style) => {
    const body: unknown[] = [];
    const existing = task.status === "QUEUED" ? [running] : [];
    const before: TaskList = {
      ...emptyList,
      items: existing,
      total: existing.length,
      statusCounts: { ...emptyList.statusCounts, RUNNING: existing.length },
    };
    const page: TaskList = {
      ...before,
      items: [task, ...existing],
      total: existing.length + 1,
      statusCounts: { ...before.statusCounts, [task.status]: 1 },
    };
    renderApp({
      tasks: async (request) => {
        if (request.method === "POST") {
          body.push(await request.json());
          return Response.json(task, { status: 201 });
        }
        return Response.json(body.length ? page : before);
      },
    });
    const { form, button } = fillTask(task.name, "4");
    fireEvent.click(button);
    const feedback = await form.findByRole("status");
    expect(feedback.textContent).toContain(message);
    expect(feedback.classList.contains(`ant-alert-${style}`)).toBe(true);
    expect(body).toEqual([{ name: task.name, requestedGpus: 4 }]);
    const table = within(screen.getByRole("region", { name: "任务" }));
    await table.findByText(task.name + " · " + task.id.slice(0, 8));
    expect(table.getAllByRole("row")[1].textContent).toContain(task.name);
    expect(within(table.getAllByRole("row")[1]).getByText("0秒")).toBeTruthy();
    expect(button.disabled).toBe(false);
  },
);

test("名称按 Unicode 码点计数，允许继续输入超过 64 个字符", () => {
  renderApp({ tasks: () => new Promise(() => {}) });
  const { form, nameInput } = fillTask("汉".repeat(64), "1");
  expect(form.getByText("64/64")).toBeTruthy();
  expect(nameInput.hasAttribute("maxlength")).toBe(false);
  fireEvent.change(nameInput, { target: { value: "汉".repeat(64) + "🚀" } });
  expect(form.getByText("65/64")).toBeTruthy();
});

/** 按“方法 路径”统计任务和节点占用的请求次数。 */
function renderSubmission(post: (request: Request) => Promise<Response>) {
  const { requests } = renderApp({
    tasks: async (request) => {
      if (request.method === "POST") return post(request);
      return Response.json(emptyList);
    },
  });
  return {
    count() {
      const counts: Record<string, number> = {};
      for (const r of requests) counts[r] = (counts[r] ?? 0) + 1;
      return counts;
    },
  };
}

// 首次加载各查询一次。
const loaded = { "GET /api/tasks": 1, "GET /api/cluster": 1 };
const submitted = { ...loaded, "POST /api/tasks": 1 };
// 结果未知时重新获取列表和节点占用。
const refreshed = {
  "GET /api/tasks": 2,
  "GET /api/cluster": 2,
  "POST /api/tasks": 1,
};

test.each([
  ["requestedGpus", "train", "0", "申请 GPU 数至少为 1"],
  ["requestedGpus", "train", "4.5", "申请 GPU 数必填且必须是整数"],
  ["name", "", "1", "任务名称不能为空。可使用 Unicode 字母"],
  ["runSeconds", "train", "1", "请求包含未定义的字段"],
  [null, "train", "1", "请求体必须是一个 JSON 对象"],
] as const)(
  "校验失败显示在对应输入框或表单下方，保留输入且不查询列表和节点占用 %#",
  async (field, name, gpuCount, message) => {
    const error: components["schemas"]["InvalidArgument"] = {
      code: "INVALID_ARGUMENT",
      message,
      details: { field, reason: message },
    };
    const bodies: unknown[] = [];
    const { count } = renderSubmission(async (request) => {
      bodies.push(await request.json());
      return Response.json(error, { status: 400 });
    });
    const { form, nameInput, gpus, button } = fillTask(name, gpuCount);
    fireEvent.click(button);
    await form.findByText(message);
    if (field === "name" || field === "requestedGpus") {
      const input = field === "name" ? nameInput : gpus;
      expect(
        form.getByRole(field === "name" ? "textbox" : "spinbutton", {
          description: message,
        }),
      ).toBe(input);
    } else {
      expect(form.getByRole("alert").textContent).toContain(message);
      expect(nameInput.hasAttribute("aria-describedby")).toBe(false);
      expect(gpus.hasAttribute("aria-describedby")).toBe(false);
    }
    expect(bodies).toEqual([{ name, requestedGpus: Number(gpuCount) }]);
    expect(nameInput.value).toBe(name);
    expect(gpus.value).toBe(gpuCount);
    expect(count()).toEqual(submitted);
    expect(button.disabled).toBe(false);
  },
);

test("提交接口不存在时显示服务端路由错误，保留输入", async () => {
  const error: components["schemas"]["Error"] = {
    code: "NOT_FOUND",
    message: "Not Found",
  };
  renderSubmission(async () => Response.json(error, { status: 404 }));
  const { form, nameInput, button } = fillTask("train", "2");
  fireEvent.click(button);
  const feedback = await form.findByRole("alert");
  expect(feedback.textContent).toContain(error.message);
  expect(feedback.classList.contains("ant-alert-error")).toBe(true);
  expect(nameInput.value).toBe("train");
});

test.each([4, 8])(
  "超过上限 %i 时在 GPU 字段下显示接口给出的上限，保留输入且不查询列表和节点占用",
  async (limit) => {
    const error: components["schemas"]["GpuRequestExceedsLimit"] = {
      code: "GPU_REQUEST_EXCEEDS_LIMIT",
      message: "申请 GPU 数超出上限",
      details: { limit },
    };
    const { count } = renderSubmission(async () =>
      Response.json(error, { status: 400 }),
    );
    const { form, nameInput, gpus, button } = fillTask("train", "9");
    fireEvent.click(button);
    expect(
      await form.findByRole("spinbutton", {
        description: new RegExp("申请 GPU 数超出上限.*" + limit),
      }),
    ).toBe(gpus);
    expect(nameInput.value).toBe("train");
    expect(gpus.value).toBe("9");
    expect(count()).toEqual(submitted);
  },
);

test("提交进行中时禁用按钮，重复点击和按回车只发一次请求，结束后可再次提交", async () => {
  const { pending, respond } = deferResponse();
  const { count } = renderSubmission(async () => {
    await pending;
    return Response.json(running, { status: 201 });
  });
  const { form, nameInput, button } = fillTask("train-v1", "4");
  fireEvent.click(button);
  fireEvent.click(button);
  await waitFor(() => expect(button.disabled).toBe(true));
  fireEvent.click(button);
  fireEvent.keyDown(nameInput, { key: "Enter" });
  // jsdom 不执行回车的默认行为，显式派发表单提交事件。
  await act(async () => {
    fireEvent.submit(nameInput.form!);
  });
  expect(count()).toEqual(submitted);
  respond();
  await form.findByText("已放行 train-v1 到 node-a 槽位 0–3");
  expect(button.disabled).toBe(false);
  fireEvent.click(button);
  await waitFor(() => expect(count()["POST /api/tasks"]).toBe(2));
});

test.each([
  ["只收到 JSON null", async () => Response.json(null, { status: 201 })],
  [
    "连接失败",
    async () => {
      throw new TypeError("Failed to fetch");
    },
  ],
  [
    "服务器内部错误",
    async () =>
      Response.json(
        { code: "INTERNAL", message: "Internal Server Error" },
        { status: 500 },
      ),
  ],
] as const)(
  "提交%s时结果未知，保留输入，刷新列表和节点占用但不重试",
  async (_, post) => {
    vi.useFakeTimers({
      toFake: ["setTimeout", "clearTimeout", "setInterval", "clearInterval"],
    });
    const { count } = renderSubmission(post);
    const { form, nameInput, gpus, button } = fillTask("train-v1", "4");
    await act(async () => {
      fireEvent.click(button);
      await vi.advanceTimersByTimeAsync(50);
    });
    expect(form.getByText("提交结果未知，请先查看任务列表")).toBeTruthy();
    expect(screen.queryByText(/重试提交|未做任何更改/)).toBeNull();
    expect(nameInput.value).toBe("train-v1");
    expect(gpus.value).toBe("4");
    expect(button.disabled).toBe(false);
    expect(count()).toEqual(refreshed);
    await act(() => vi.advanceTimersByTimeAsync(15000));
    expect(count()["POST /api/tasks"]).toBe(1);
  },
);

test("提交超时后提示结果未知，并重新查询列表和节点占用", async () => {
  const { count } = renderSubmission(unresponsiveFetch());
  const { form, button, nameInput, gpus } = fillTask("train", "2");
  fireEvent.click(button);
  await form.findByText(
    "提交结果未知，请先查看任务列表",
    {},
    { timeout: 4500 },
  );
  await waitFor(() => expect(count()).toEqual(refreshed));
  expect(nameInput.value).toBe("train");
  expect(gpus.value).toBe("2");
  expect(button.disabled).toBe(false);
});

test("初次列表请求未返回时提交成功，也要重新查询并显示新列表", async () => {
  let submitted = false;
  renderApp({
    tasks: async (request) => {
      if (request.method === "POST") {
        submitted = true;
        return Response.json(running, { status: 201 });
      }
      if (!submitted) return new Promise(() => {});
      return Response.json({
        ...emptyList,
        items: [running],
        total: 1,
        statusCounts: { ...emptyList.statusCounts, RUNNING: 1 },
      } satisfies TaskList);
    },
  });
  fireEvent.click(fillTask("train-v1", "4").button);
  await screen.findByText("train-v1 · d4e5f6a7");
});

test("第一项提交已发出但按钮尚未重绘时也不重复提交", async () => {
  vi.useFakeTimers({ toFake: ["setTimeout", "clearTimeout"] });
  const { count } = renderSubmission(() => new Promise(() => {}));
  const { button } = fillTask("train-v1", "4");
  await act(async () => {
    fireEvent.click(button);
  });
  expect(count()).toEqual(submitted);
  await act(async () => {
    fireEvent.click(button);
  });
  expect(count()).toEqual(submitted);
});

test.each(["4.0000000000000001", "9223372036854775807"])(
  "按输入的精度提交 GPU 数 %s，交给后端判断",
  async (value) => {
    let body = "";
    renderSubmission(async (request) => {
      body = await request.text();
      const error = value.includes(".")
        ? {
            code: "INVALID_ARGUMENT",
            message: "申请 GPU 数必填且必须是整数",
            details: {
              field: "requestedGpus",
              reason: "申请 GPU 数必填且必须是整数",
            },
          }
        : {
            code: "GPU_REQUEST_EXCEEDS_LIMIT",
            message: "申请 GPU 数超出上限",
            details: { limit: 4 },
          };
      return Response.json(error, { status: 400 });
    });
    const { button } = fillTask("训练  任务", "00" + value);
    fireEvent.click(button);
    await waitFor(() => expect(body).toContain(`"requestedGpus":${value}`));
    expect(JSON.parse(body).name).toBe("训练  任务");
  },
);

test("提交成功但刷新失败时标明旧列表的时间，重新加载只查询列表", async () => {
  vi.useFakeTimers({ toFake: ["Date"] });
  vi.setSystemTime(new Date(2026, 0, 1, 9, 5, 3));
  const before: TaskList = {
    ...emptyList,
    items: [running],
    total: 1,
    statusCounts: { ...emptyList.statusCounts, RUNNING: 1 },
  };
  const requests: string[] = [];
  renderApp({
    tasks: async (request) => {
      requests.push(request.method);
      if (request.method === "POST")
        return Response.json(queued, { status: 201 });
      if (requests.length === 1) return Response.json(before);
      if (requests.length === 3) {
        return Response.json(
          { code: "INTERNAL", message: "Internal Server Error" },
          { status: 500 },
        );
      }
      return Response.json({
        ...before,
        items: [queued, running],
        total: 2,
        statusCounts: { ...before.statusCounts, QUEUED: 1 },
      } satisfies TaskList);
    },
  });
  const table = within(screen.getByRole("region", { name: "任务" }));
  await table.findByText("train-v1 · d4e5f6a7");
  const queueCount = overviewValue("排队");
  const filters = table.getByRole("group", { name: "按状态筛选" });
  const opacity = (element: Element) =>
    Number(getComputedStyle(element).opacity || "1");
  const freshCount = opacity(queueCount);
  const freshFilters = opacity(filters);
  vi.setSystemTime(new Date(2026, 0, 1, 9, 6, 0));
  fireEvent.click(fillTask("X", "4").button);
  await screen.findByText("已排队：总量不足，全局空闲 0 个");
  await table.findByText("未能更新，以下为 09:05:03 的数据");
  expect(table.queryByText("加载失败")).toBeNull();
  expect(table.getByText("train-v1 · d4e5f6a7")).toBeTruthy();
  expect(queueCount.textContent).toBe("0");
  expect(opacity(queueCount)).toBeLessThan(freshCount);
  expect(opacity(filters)).toBeLessThan(freshFilters);

  fireEvent.click(table.getByRole("button", { name: "重新加载" }));
  await table.findByText("X · b0123456");
  expect(queueCount.textContent).toBe("1");
  expect(opacity(queueCount)).toBe(freshCount);
  expect(opacity(filters)).toBe(freshFilters);
  expect(table.queryByText(/未能更新/)).toBeNull();
  expect(requests).toEqual(["GET", "POST", "GET", "GET"]);
});

test("任务列表首次加载失败时没有旧数据时间，重新加载后显示计数", async () => {
  let available = false;
  renderApp({
    tasks: async () => {
      if (!available) throw new TypeError("Failed to fetch");
      return Response.json(emptyList);
    },
  });
  const table = within(screen.getByRole("region", { name: "任务" }));
  await table.findByText("加载失败");
  expect(table.queryByText(/未能更新/)).toBeNull();
  expect(overviewValue("运行").textContent).toBe("—");
  available = true;
  fireEvent.click(table.getByRole("button", { name: "重新加载" }));
  await waitFor(() => expect(table.queryByText("加载失败")).toBeNull());
  await waitFor(() => expect(overviewValue("运行").textContent).toBe("0"));
});
