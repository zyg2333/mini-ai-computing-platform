import { QueryClient } from "@tanstack/react-query";
import { cleanup, render } from "@testing-library/react";
import { afterEach, beforeEach, vi } from "vitest";
import { createApiClient } from "./api/client";
import type { components } from "./api/schema";
import App from "./App";
import "./styles/global.css";

type SystemInfo = components["schemas"]["SystemInfo"];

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

export const emptyList: components["schemas"]["TaskList"] = {
  items: [],
  total: 0,
  page: 1,
  pageSize: 20,
  statusCounts: { QUEUED: 0, RUNNING: 0, COMPLETED: 0, CANCELED: 0 },
};

export function renderApp({
  system,
  tasks,
}: {
  system?: Fetch;
  tasks?: Fetch;
}) {
  const api = createApiClient(async (request) => {
    switch (new URL(request.url).pathname) {
      case "/api/system":
        return system ? system(request) : Response.json(systemInfo());
      case "/api/tasks":
        if (tasks) return tasks(request);
        if (request.method === "GET") return Response.json(emptyList);
    }
    return Response.json(
      { code: "NOT_FOUND", message: "Not Found" },
      { status: 404 },
    );
  });
  const queryClient = new QueryClient({
    defaultOptions: { queries: { retry: false } },
  });
  render(<App api={api} queryClient={queryClient} />);
}
