import {
  act,
  fireEvent,
  screen,
  waitFor,
  within,
} from "@testing-library/react";
import { expect, test, vi } from "vitest";
import type { components } from "./api/schema";
import { emptyList, renderApp, unresponsiveFetch } from "./testApp";

type Task = components["schemas"]["Task"];
const running: Task = {
  id: "c0123456-8910-4000-8000-000000000003",
  name: "C",
  requestedGpus: 1,
  status: "RUNNING",
  submittedAt: "2026-01-01T10:00:00Z",
  admittedAt: "2026-01-01T10:00:01Z",
  endedAt: null,
  placement: { nodeName: "node-a", slots: [0] },
  queueReason: null,
  waitSeconds: 1,
};
const completed: Task = {
  ...running,
  status: "COMPLETED",
  placement: null,
  endedAt: "2026-01-01T10:00:05Z",
};
const canceled: Task = { ...completed, status: "CANCELED" };

function page(...items: Task[]): components["schemas"]["TaskList"] {
  const statusCounts = { ...emptyList.statusCounts };
  for (const task of items) statusCounts[task.status]++;
  return { ...emptyList, items, total: items.length, statusCounts };
}

const complete = `POST /api/tasks/${running.id}/complete`;
const cancel = `POST /api/tasks/${running.id}/cancel`;
const queries = ["GET /api/tasks", "GET /api/cluster"];

test("请求进行中只禁用对应任务的操作，连续点击只发一次", async () => {
  const other: Task = {
    ...running,
    id: "a0123456-8910-4000-8000-000000000001",
    name: "A",
    placement: { nodeName: "node-a", slots: [1] },
  };
  const { requests } = renderApp({
    tasks: async (request) => {
      if (request.method === "GET") return Response.json(page(running, other));
      return new Promise(() => {});
    },
  });
  const c = within((await screen.findByText("C · c0123456")).closest("tr")!);
  const a = within(screen.getByText("A · a0123456").closest("tr")!);
  const button = c.getByRole<HTMLButtonElement>("button", { name: "完成" });
  fireEvent.click(button);
  fireEvent.click(button);
  await waitFor(() => expect(button.disabled).toBe(true));
  expect(
    c.getByRole<HTMLButtonElement>("button", { name: "取消" }).disabled,
  ).toBe(true);
  expect(
    a.getByRole<HTMLButtonElement>("button", { name: "完成" }).disabled,
  ).toBe(false);
  expect(requests).toEqual([...queries, complete]);
});

test("排队只可取消，运行中可完成或取消，终态没有操作", async () => {
  const queued: Task = {
    ...running,
    id: "a0123456-8910-4000-8000-000000000001",
    name: "A",
    status: "QUEUED",
    admittedAt: null,
    placement: null,
    queueReason: {
      kind: "INSUFFICIENT_TOTAL",
      totalFree: 0,
      maxNodeFree: null,
    },
  };
  const tasks = page(
    queued,
    running,
    { ...completed, id: "b0123456-8910-4000-8000-000000000002", name: "B" },
    { ...canceled, id: "d0123456-8910-4000-8000-000000000004", name: "D" },
  );
  renderApp({ tasks: async () => Response.json(tasks) });
  await screen.findByText("QUEUED");
  const row = (status: string) =>
    within(screen.getByText(status).closest("tr")!);
  expect(row("QUEUED").queryByRole("button", { name: "完成" })).toBeNull();
  expect(row("QUEUED").getByRole("button", { name: "取消" })).toBeTruthy();
  expect(row("RUNNING").getByRole("button", { name: "完成" })).toBeTruthy();
  expect(row("RUNNING").getByRole("button", { name: "取消" })).toBeTruthy();
  expect(row("COMPLETED").queryByRole("button")).toBeNull();
  expect(row("CANCELED").queryByRole("button")).toBeNull();
});

test.each([true, false])("取消需要一次确认，确认=%s", async (confirm) => {
  let posted = false;
  const { requests } = renderApp({
    tasks: async (request) => {
      if (request.method === "GET")
        return Response.json(page(posted ? canceled : running));
      posted = true;
      return Response.json({
        changed: true,
        task: canceled,
      } satisfies components["schemas"]["TaskChange"]);
    },
  });
  fireEvent.click(await screen.findByRole("button", { name: "取消" }));
  const choice = await screen.findByRole("button", {
    name: confirm ? "确认取消" : "保留任务",
  });
  expect(requests).toEqual(queries);
  fireEvent.click(choice);
  if (confirm) {
    await screen.findByText("已取消 C");
    await screen.findByText("CANCELED");
    expect(requests).toEqual([...queries, cancel, ...queries]);
  } else {
    // jsdom 不触发动画结束事件，等待确认框完成退出动画并移除。
    await waitFor(() => expect(choice.isConnected).toBe(false), {
      timeout: 2000,
    });
    expect(requests).toEqual(queries);
  }
});

test.each([
  [false, "C 已是 COMPLETED，无变化", "info"],
  [true, "已完成 C", "success"],
] as const)(
  "完成返回 changed=%s，按实际结果提示并等待查询更新表格",
  async (changed, message, style) => {
    let posted = false;
    let respond!: (response: Response) => void;
    const refreshed = new Promise<Response>((resolve) => {
      respond = resolve;
    });
    const { requests } = renderApp({
      tasks: async (request) => {
        if (request.method === "GET")
          return posted ? refreshed : Response.json(page(running));
        posted = true;
        return Response.json({
          changed,
          task: completed,
        } satisfies components["schemas"]["TaskChange"]);
      },
    });
    fireEvent.click(await screen.findByRole("button", { name: "完成" }));
    const feedback = await screen.findByText(message);
    expect(
      feedback
        .closest('[role="status"]')
        ?.classList.contains(`ant-notification-notice-${style}`),
    ).toBe(true);
    expect(screen.getByText("RUNNING")).toBeTruthy();
    expect(requests).toEqual([...queries, complete, ...queries]);
    respond(Response.json(page(completed)));
    await screen.findByText("COMPLETED");
  },
);

const conflict: components["schemas"]["StateConflict"] = {
  code: "STATE_CONFLICT",
  message: "任务当前为 CANCELED，无法标记为完成",
  details: { taskId: running.id, status: "CANCELED", operation: "complete" },
};
const missing: components["schemas"]["TaskNotFound"] = {
  code: "TASK_NOT_FOUND",
  message: "找不到这项任务",
};

test.each([
  [409, conflict, page(canceled)],
  [404, missing, emptyList],
] as const)(
  "完成返回 %i，显示服务端错误并重新获取任务和节点占用",
  async (status, error, after) => {
    let changed = false;
    const { requests } = renderApp({
      tasks: async (request) => {
        if (request.method === "GET")
          return Response.json(changed ? after : page(running));
        changed = true;
        return Response.json(error, { status });
      },
    });
    fireEvent.click(await screen.findByRole("button", { name: "完成" }));
    await waitFor(() => expect(screen.queryByText("RUNNING")).toBeNull());
    if (status === 409) expect(screen.getByText("CANCELED")).toBeTruthy();
    const feedback = await screen.findByRole("alert");
    expect(feedback.textContent).toContain(error.message);
    expect(feedback.textContent).toContain("完成 C · c0123456");
    expect(feedback.classList.contains("ant-notification-notice-error")).toBe(
      true,
    );
    expect(within(feedback).queryByRole("button", { name: "重试" })).toBeNull();
    expect(requests).toEqual([...queries, complete, ...queries]);
  },
);

test.each([
  [404, "NOT_FOUND", "Not Found"],
  [405, "METHOD_NOT_ALLOWED", "Method Not Allowed"],
] as const)(
  "完成请求遇到路由错误 %i 时显示服务端错误，不提供重试",
  async (status, code, message) => {
    renderApp({
      tasks: async (request) => {
        if (request.method === "GET") return Response.json(page(running));
        return Response.json(
          { code, message } satisfies components["schemas"]["Error"],
          {
            status,
            headers: status === 405 ? { Allow: "GET, HEAD" } : undefined,
          },
        );
      },
    });
    fireEvent.click(await screen.findByRole("button", { name: "完成" }));
    const feedback = await screen.findByRole("alert");
    expect(feedback.textContent).toContain(message);
    expect(feedback.classList.contains("ant-notification-notice-error")).toBe(
      true,
    );
    expect(screen.queryByText("操作结果未知")).toBeNull();
    expect(screen.queryByRole("button", { name: "重试" })).toBeNull();
  },
);

test.each([
  ["连接失败", false, "C 已是 COMPLETED，无变化"],
  ["INTERNAL", true, "已完成 C"],
  ["代理错误", false, "C 已是 COMPLETED，无变化"],
] as const)(
  "完成遇到%s时刷新但不自动重试，手动重试后显示实际响应",
  async (failure, changed, message) => {
    vi.useFakeTimers({
      toFake: ["setTimeout", "clearTimeout", "setInterval", "clearInterval"],
    });
    let posts = 0;
    const { requests } = renderApp({
      tasks: async (request) => {
        if (request.method === "GET") {
          // 连接断开时写操作可能已经生效，刷新后行上没有操作按钮。
          const ended = posts > 1 || (posts === 1 && !changed);
          return Response.json(page(ended ? completed : running));
        }
        posts++;
        if (posts === 1) {
          if (failure === "连接失败") throw new TypeError("Failed to fetch");
          if (failure === "代理错误") {
            return Response.json(
              { code: "BAD_GATEWAY", message: "Bad Gateway" },
              { status: 502 },
            );
          }
          return Response.json(
            { code: "INTERNAL", message: "Internal Server Error" },
            { status: 500 },
          );
        }
        return Response.json({
          changed,
          task: completed,
        } satisfies components["schemas"]["TaskChange"]);
      },
    });
    const advance = (ms: number) => act(() => vi.advanceTimersByTimeAsync(ms));
    await advance(50);
    fireEvent.click(screen.getByRole("button", { name: "完成" }));
    await advance(50);
    expect(screen.getByText("操作结果未知")).toBeTruthy();
    expect(screen.queryByText(/未做任何更改/)).toBeNull();
    expect(requests).toEqual([...queries, complete, ...queries]);
    await advance(15000);
    const writes = () => requests.filter((r) => r.startsWith("POST"));
    expect(writes()).toEqual([complete]);
    fireEvent.click(screen.getByRole("button", { name: "重试" }));
    await advance(50);
    expect(writes()).toEqual([complete, complete]);
    expect(screen.getByText(message)).toBeTruthy();
    expect(screen.queryByText("操作结果未知")).toBeNull();
    expect(screen.queryByRole("button", { name: "重试" })).toBeNull();
  },
);

test("取消超时后重试同一请求，显示重试时的状态冲突", async () => {
  const timeout = unresponsiveFetch();
  const error: components["schemas"]["StateConflict"] = {
    code: "STATE_CONFLICT",
    message: "任务当前为 COMPLETED，无法取消",
    details: { taskId: running.id, status: "COMPLETED", operation: "cancel" },
  };
  let posts = 0;
  const { requests } = renderApp({
    tasks: async (request) => {
      if (request.method === "GET")
        return Response.json(page(posts ? completed : running));
      if (++posts === 1) return timeout(request);
      return Response.json(error, { status: 409 });
    },
  });
  const button = await screen.findByRole<HTMLButtonElement>("button", {
    name: "取消",
  });
  fireEvent.click(button);
  fireEvent.click(await screen.findByRole("button", { name: "确认取消" }));
  await waitFor(() => expect(button.disabled).toBe(true));
  await screen.findByText("操作结果未知", {}, { timeout: 4500 });
  await screen.findByText("COMPLETED");
  expect(requests).toEqual([...queries, cancel, ...queries]);
  fireEvent.click(screen.getByRole("button", { name: "重试" }));
  await screen.findByText(error.message);
  expect(screen.getByRole("alert").textContent).toContain("取消 C · c0123456");
  expect(requests).toEqual([
    ...queries,
    cancel,
    ...queries,
    cancel,
    ...queries,
  ]);
  expect(screen.queryByRole("button", { name: "重试" })).toBeNull();
}, 8000);
