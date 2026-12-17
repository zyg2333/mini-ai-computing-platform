import { QueryClient } from "@tanstack/react-query";
import { act, cleanup, render, screen } from "@testing-library/react";
import { afterEach, expect, test, vi } from "vitest";
import { createApiClient } from "./api/client";
import App from "./App";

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

test("等待系统信息时显示加载中", () => {
  renderApp(() => new Promise(() => {}));
  expect(screen.getByRole("status").textContent).toContain("加载中");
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
    return Response.json({ version: "v1.2.3", schemaVersion: 7 });
  });

  await screen.findByText("已连接");
  const status = screen.getByRole("status").textContent;
  expect(status).toContain("版本 v1.2.3");
  expect(status).toContain("schema v7");
});

test("网络不可达时显示连接失败", async () => {
  renderApp(async () => {
    throw new TypeError("Failed to fetch");
  });
  await screen.findByText("连接失败");
  expect(screen.getByRole("status").textContent).toContain("无法连接到后端");
});

test("开发代理返回空错误响应时仍然提示无法连接", async () => {
  renderApp(async () => new Response(null, { status: 502 }));
  await screen.findByText("连接失败");
  expect(screen.getByRole("status").textContent).toContain("无法连接到后端");
});

test("后端迟迟没有响应时结束加载并显示连接失败", async () => {
  renderApp(
    ({ signal }) =>
      new Promise((_, reject) => {
        signal.addEventListener("abort", () => reject(signal.reason));
      }),
  );

  await screen.findByText("连接失败", {}, { timeout: 4500 });
});

test("连接中断时自动用后端错误提示替换旧版本信息", async () => {
  vi.useFakeTimers({ toFake: ["setInterval", "clearInterval"] });
  let available = true;
  renderApp(async () =>
    available
      ? Response.json({ version: "dev", schemaVersion: 0 })
      : Response.json(
          { code: "INTERNAL", message: "Internal Server Error" },
          { status: 500 },
        ),
  );
  await screen.findByText("已连接");
  expect(screen.getByRole("status").textContent).toContain("schema v0");

  available = false;
  await act(() => vi.advanceTimersByTimeAsync(5000));
  await screen.findByText("连接失败");
  const status = screen.getByRole("status").textContent;
  expect(status).toContain("Internal Server Error");
  expect(status).not.toContain("schema v0");
});
