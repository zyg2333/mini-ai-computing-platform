import { QueryClient } from "@tanstack/react-query";
import { act, cleanup, render, screen } from "@testing-library/react";
import { afterEach, expect, test, vi } from "vitest";
import { createApiClient } from "./api/client";
import type { components } from "./api/schema";
import App from "./App";
import "./styles/global.css";

type SystemInfo = components["schemas"]["SystemInfo"];

function systemInfo(overrides: Partial<SystemInfo> = {}): SystemInfo {
  return {
    version: "dev",
    schemaVersion: 0,
    mode: "sim",
    queuePolicy: "runnable-first",
    placement: "best-fit",
    ...overrides,
  };
}

afterEach(() => {
  cleanup();
  vi.useRealTimers();
});

function renderApp(fetch: (request: Request) => Promise<Response>) {
  const queryClient = new QueryClient({
    defaultOptions: { queries: { retry: false } },
  });
  render(<App api={createApiClient(fetch)} queryClient={queryClient} />);
}

function nextPoll() {
  return act(() => vi.advanceTimersToNextTimerAsync());
}

test("页面从上到下依次为顶栏、概览、节点占用、提交表单和任务表格", () => {
  renderApp(() => new Promise(() => {}));

  const blocks = [
    screen.getByRole("banner"),
    screen.getByRole("region", { name: "概览" }),
    screen.getByRole("region", { name: "节点占用" }),
    screen.getByRole("region", { name: "提交任务" }),
    screen.getByRole("region", { name: "任务" }),
  ];
  for (const [above, below] of blocks
    .slice(0, -1)
    .map((b, i) => [b, blocks[i + 1]])) {
    expect(
      above.compareDocumentPosition(below) & Node.DOCUMENT_POSITION_FOLLOWING,
    ).toBeTruthy();
  }
  expect(screen.getByRole("banner").textContent).toContain(
    "Mini AI Computing Platform",
  );
});

test.each([
  [
    systemInfo({ queuePolicy: "strict-fifo", placement: "first-fit" }),
    ["模拟模式", "严格先来", "First Fit"],
  ],
  [systemInfo(), ["模拟模式", "可运行优先", "Best Fit"]],
])(
  "顶栏显示系统信息返回的执行模式、队列规则和放置规则 %#",
  async (info, shown) => {
    renderApp(async () => Response.json(info));

    await screen.findByText("已连接");
    const settings = screen.getByRole("list", { name: "启动设置" });
    expect(
      Array.from(settings.querySelectorAll("li"), (item) => item.textContent),
    ).toEqual(shown);
    expect(screen.getByRole("banner").contains(settings)).toBe(true);
  },
);

test("等待系统信息时显示加载中", () => {
  renderApp(() => new Promise(() => {}));
  expect(screen.getByRole("status").textContent).toContain("加载中");
});

test("同页其他状态提示不会套用系统状态的卡片和文字样式", () => {
  renderApp(() => new Promise(() => {}));
  render(
    <>
      <p role="status" data-state="success">
        <span>操作完成</span>
      </p>
      <p>
        <span>普通提示</span>
      </p>
    </>,
  );

  const notice = screen.getByText("操作完成");
  const plain = screen.getByText("普通提示");
  expect(getComputedStyle(notice.parentElement!).boxShadow).toBe(
    getComputedStyle(plain.parentElement!).boxShadow,
  );
  expect(getComputedStyle(notice).color).toBe(getComputedStyle(plain).color);
});

test("从同源系统接口取得平台版本和 schema 版本后显示已连接", async () => {
  renderApp(async (request) => {
    if (
      request.method !== "GET" ||
      request.url !== new URL("/api/system", window.location.href).href
    ) {
      return Response.json(
        { code: "NOT_FOUND", message: "Not Found" },
        { status: 404 },
      );
    }
    return Response.json(systemInfo({ version: "v1.2.3", schemaVersion: 7 }));
  });

  await screen.findByText("已连接");
  const status = screen.getByRole("status").textContent;
  expect(status).toContain("版本 v1.2.3");
  expect(status).toContain("schema v7");
});

test.each([
  ["网络不可达", () => Promise.reject(new TypeError("Failed to fetch"))],
  ["开发代理返回空错误响应", async () => new Response(null, { status: 502 })],
  [
    "代理错误响应只有 message、缺少 API 错误码",
    async () =>
      Response.json({ message: "Upstream unavailable" }, { status: 502 }),
  ],
])("%s时提示无法连接到后端", async (_, fetch) => {
  renderApp(fetch);
  await screen.findByText("连接失败");
  expect(screen.getByRole("status").textContent).toContain("无法连接到后端");
});

test("后端迟迟没有响应时结束加载并显示连接失败", async () => {
  // 进行中的真实 fetch 会持有 Request。Request 只通过弱引用跟随调用方的
  // signal，模拟的 fetch 不持有它时，垃圾回收会让超时的中止丢失。
  const inFlight: Request[] = [];
  renderApp((request) => {
    inFlight.push(request);
    return new Promise((_, reject) => {
      request.signal.addEventListener("abort", () =>
        reject(request.signal.reason),
      );
    });
  });

  await screen.findByText("连接失败", {}, { timeout: 4500 });
});

test("连接中断时自动用后端错误提示替换旧版本信息", async () => {
  vi.useFakeTimers({ toFake: ["setInterval", "clearInterval"] });
  let available = true;
  renderApp(async () =>
    available
      ? Response.json(systemInfo())
      : Response.json(
          { code: "INTERNAL", message: "Internal Server Error" },
          { status: 500 },
        ),
  );
  await screen.findByText("已连接");
  expect(screen.getByRole("status").textContent).toContain("schema v0");
  expect(screen.getByRole("banner").textContent).toContain("可运行优先");

  available = false;
  await nextPoll();
  await screen.findByText("连接失败");
  const status = screen.getByRole("status").textContent;
  expect(status).toContain("Internal Server Error");
  expect(status).not.toContain("schema v0");
  expect(screen.getByRole("banner").textContent).not.toContain("可运行优先");
});

test("浏览器报告离线时仍能检测本地后端断开和恢复", async () => {
  vi.useFakeTimers({ toFake: ["setInterval", "clearInterval"] });
  let available = true;
  renderApp(async () => {
    if (!available) throw new TypeError("Failed to fetch");
    return Response.json(systemInfo());
  });
  await screen.findByText("已连接");

  window.dispatchEvent(new Event("offline"));
  try {
    available = false;
    await nextPoll();
    await screen.findByText("连接失败");

    available = true;
    await nextPoll();
    await screen.findByText("已连接");
  } finally {
    window.dispatchEvent(new Event("online"));
  }
});
