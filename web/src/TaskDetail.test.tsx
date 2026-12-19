import { fireEvent, screen, waitFor, within } from "@testing-library/react";
import { expect, test, vi } from "vitest";
import type { components } from "./api/schema";
import { freeCluster, occupy, renderApp, taskPage } from "./testApp";

// 列表和写操作返回的任务视图不带事件，只有详情接口返回事件。
type Task = components["schemas"]["Task"] & { events?: never };
type TaskDetail = components["schemas"]["TaskDetail"];
type TaskEvent = components["schemas"]["TaskEvent"];

const at = (second: number) => `2026-01-01T10:00:0${second}Z`;
const local = (iso: string) => new Date(iso).toLocaleString();

const a: Task = {
  id: "a0123456-8910-4000-8000-000000000001",
  name: "A",
  requestedGpus: 4,
  status: "RUNNING",
  submittedAt: at(0),
  admittedAt: at(0),
  endedAt: null,
  placement: { nodeName: "node-a", slots: [0, 1, 2, 3] },
  queueReason: null,
  waitSeconds: 0,
};
const c: Task = {
  ...a,
  id: "c0123456-8910-4000-8000-000000000003",
  name: "C",
  requestedGpus: 1,
  status: "QUEUED",
  submittedAt: at(2),
  admittedAt: null,
  placement: null,
  queueReason: { kind: "INSUFFICIENT_TOTAL", totalFree: 0, maxNodeFree: null },
};

function submitted(task: Task): TaskEvent {
  return {
    kind: "SUBMITTED",
    occurredAt: task.submittedAt,
    details: { name: task.name, requestedGpus: task.requestedGpus },
  };
}

function admitted(task: Task): TaskEvent {
  return {
    kind: "ADMITTED",
    occurredAt: task.admittedAt!,
    details: task.placement!,
  };
}

function detail(task: Task, ...events: TaskEvent[]): TaskDetail {
  return { ...task, events: [submitted(task), ...events] };
}

/** 运行中的任务结束后的视图：保留放行时间，不再有放置。 */
function ended(task: Task, status: "COMPLETED" | "CANCELED"): Task {
  return { ...task, status, placement: null, endedAt: at(5) };
}

const completedA = ended(a, "COMPLETED");
const completedADetail = detail(completedA, admitted(a), {
  kind: "COMPLETED",
  occurredAt: at(5),
  details: { released: a.placement },
});
const canceledC: Task = {
  ...c,
  status: "CANCELED",
  queueReason: null,
  endedAt: at(4),
};
const canceledCDetail = detail(canceledC, {
  kind: "CANCELED",
  occurredAt: at(4),
  details: { released: null },
});

type TaskChange = components["schemas"]["TaskChange"];

/** 按请求的操作返回对应任务的结束视图，`changed` 相同。 */
function changes(results: { complete?: Task; cancel?: Task }, changed = true) {
  return (request: Request) => {
    const operation = request.url.endsWith("/complete") ? "complete" : "cancel";
    const task = results[operation]!;
    return Response.json({ changed, task } satisfies TaskChange);
  };
}

/** 按路径返回列表和详情；写操作交给 `write`。 */
function server(
  list: () => Task[],
  details: () => TaskDetail[],
  write?: (request: Request) => Response | Promise<Response>,
) {
  return async (request: Request) => {
    const path = new URL(request.url).pathname;
    if (request.method !== "GET") return write!(request);
    if (path === "/api/tasks") return Response.json(taskPage(...list()));
    const found = details().find((d) => path === `/api/tasks/${d.id}`);
    if (found) return Response.json(found);
    return Response.json(
      { code: "TASK_NOT_FOUND", message: "找不到这项任务" },
      { status: 404 },
    );
  };
}

function row(label: string) {
  return within(screen.getByText(label).closest("tr")!);
}

/** 时间线中每条事件的文字和按本地时区显示的发生时间。 */
function timeline(drawer: HTMLElement) {
  return within(drawer)
    .getAllByRole("listitem")
    .map((item) => {
      const time = item.querySelector("time")!.textContent!;
      return [item.textContent!.replace(time, ""), time];
    });
}

test("点击任务行打开详情，显示可复制的完整 ID、字段和事件时间线", async () => {
  const writeText = vi.fn(() => Promise.resolve());
  Object.defineProperty(navigator, "clipboard", {
    value: { writeText },
    configurable: true,
  });
  renderApp({
    tasks: server(
      () => [canceledC, completedA],
      () => [canceledCDetail, completedADetail],
    ),
  });
  fireEvent.click(await screen.findByText("A · a0123456"));
  const drawer = await screen.findByRole("dialog", { name: "A" });
  await within(drawer).findByText(a.id);
  expect(within(drawer).getByText("COMPLETED")).toBeTruthy();
  expect(within(drawer).getByText("4 GPU")).toBeTruthy();
  expect(within(drawer).getByText("等待 0秒")).toBeTruthy();
  expect(timeline(drawer)).toEqual([
    ["提交A，申请 4 个 GPU", local(at(0))],
    ["放行node-a 槽位 0–3", local(at(0))],
    ["完成归还 node-a 槽位 0–3", local(at(5))],
  ]);
  fireEvent.click(within(drawer).getByRole("button", { name: "复制" }));
  await waitFor(() => expect(writeText).toHaveBeenCalledWith(a.id));

  // 终态行的操作列是空的，点击它和点击行内其他位置一样。
  fireEvent.click(row("C · c0123456").getAllByRole("cell").at(-1)!);
  const switched = await screen.findByRole("dialog", { name: "C" });
  await within(switched).findByText(c.id);
  expect(timeline(switched)).toEqual([
    ["提交C，申请 1 个 GPU", local(at(2))],
    ["取消未占用资源", local(at(4))],
  ]);
});

const b: Task = {
  ...a,
  id: "b0123456-8910-4000-8000-000000000002",
  name: "B",
  requestedGpus: 2,
  submittedAt: at(1),
  admittedAt: at(1),
  placement: { nodeName: "node-b", slots: [0, 1] },
};
const runningA = detail(a, admitted(a));
const runningB = detail(b, admitted(b));
const canceledA = ended(a, "CANCELED");

test.each([
  ["完成", null],
  ["取消", "确认取消"],
  ["取消", "保留任务"],
] as const)("抽屉关闭时点击%s（%s），抽屉保持关闭", async (action, choice) => {
  const { requests } = renderApp({
    tasks: server(
      () => [a],
      () => [runningA],
      changes({ complete: completedA, cancel: canceledA }),
    ),
  });
  await screen.findByText("A · a0123456");
  fireEvent.click(row("A · a0123456").getByRole("button", { name: action }));
  if (choice)
    fireEvent.click(await screen.findByRole("button", { name: choice }));
  if (choice !== "保留任务")
    await waitFor(() => expect(requests).toHaveLength(5));
  expect(screen.queryByRole("dialog")).toBeNull();
  expect(requests.filter((r) => r.startsWith("GET /api/tasks/"))).toEqual([]);
});

test("打开一项任务的详情时，在另一行取消任务，请求发给该行，抽屉仍显示原任务", async () => {
  let canceled = false;
  const { requests } = renderApp({
    tasks: server(
      () => [b, canceled ? canceledA : a],
      () => [runningA, runningB],
      (request) => {
        canceled = true;
        return changes({ cancel: canceledA })(request);
      },
    ),
  });
  fireEvent.click(await screen.findByText("B · b0123456"));
  const drawer = await screen.findByRole("dialog", { name: "B" });
  expect(drawer.getAttribute("aria-modal")).not.toBe("true");
  fireEvent.click(row("A · a0123456").getByRole("button", { name: "取消" }));
  fireEvent.click(await screen.findByRole("button", { name: "确认取消" }));
  await screen.findByText("已取消 A");
  expect(requests.filter((r) => r.startsWith("POST"))).toEqual([
    `POST /api/tasks/${a.id}/cancel`,
  ]);
  expect(screen.getByRole("dialog", { name: "B" })).toBe(drawer);
  expect(within(drawer).getByText(b.id)).toBeTruthy();
});

test("打开排队任务 C 的详情后在表格中完成 A，抽屉仍显示 C，刷新后显示 C 已放行", async () => {
  let done = false;
  const runningC: Task = {
    ...c,
    status: "RUNNING",
    admittedAt: at(5),
    queueReason: null,
    placement: { nodeName: "node-a", slots: [0] },
    waitSeconds: 3,
  };
  const { requests } = renderApp({
    tasks: server(
      () => (done ? [runningC, b, completedA] : [c, b, a]),
      () =>
        done
          ? [detail(runningC, admitted(runningC)), completedADetail]
          : [detail(c), runningA],
      (request) => {
        done = true;
        return changes({ complete: completedA })(request);
      },
    ),
  });
  fireEvent.click(await screen.findByText("C · c0123456"));
  const drawer = await screen.findByRole("dialog", { name: "C" });
  await within(drawer).findByText("总量不足，全局空闲 0 个");
  fireEvent.click(row("A · a0123456").getByRole("button", { name: "完成" }));
  await within(drawer).findByText("RUNNING");
  expect(screen.getByRole("dialog", { name: "C" })).toBe(drawer);
  // 当前放置和放行事件各一处。
  expect(within(drawer).getAllByText("node-a 槽位 0")).toHaveLength(2);
  expect(timeline(drawer)).toEqual([
    ["提交C，申请 1 个 GPU", local(at(2))],
    ["放行node-a 槽位 0", local(at(5))],
  ]);
  const detailC = `GET /api/tasks/${c.id}`;
  expect(requests).toEqual([
    "GET /api/tasks",
    "GET /api/cluster",
    detailC,
    `POST /api/tasks/${a.id}/complete`,
    "GET /api/tasks",
    "GET /api/cluster",
    detailC,
  ]);
});

// 页面仍显示 A 在运行，但别处已经取消了它。
const conflict: components["schemas"]["StateConflict"] = {
  code: "STATE_CONFLICT",
  message: "任务当前为 CANCELED，无法标记为完成",
  details: { taskId: a.id, status: "CANCELED", operation: "complete" },
};

const notFound = () =>
  Response.json(
    { code: "TASK_NOT_FOUND", message: "找不到这项任务" },
    { status: 404 },
  );

test.each([
  ["完成", "changed=false", changes({ complete: completedA }, false)],
  ["完成", "409", () => Response.json(conflict, { status: 409 })],
  ["完成", "404", notFound],
  ["取消", "changed=false", changes({ cancel: canceledA }, false)],
] as const)(
  "详情打开时%s得到 %s，重新请求列表、节点占用和详情",
  async (action, _, write) => {
    const { requests } = renderApp({
      tasks: server(
        () => [a],
        () => [runningA],
        write,
      ),
    });
    fireEvent.click(await screen.findByText("A · a0123456"));
    await within(await screen.findByRole("dialog")).findByText(a.id);
    const before = requests.length;
    fireEvent.click(row("A · a0123456").getByRole("button", { name: action }));
    if (action === "取消")
      fireEvent.click(await screen.findByRole("button", { name: "确认取消" }));
    await waitFor(() => expect(requests.length).toBe(before + 4));
    const operation = action === "完成" ? "complete" : "cancel";
    expect(requests.slice(before)).toEqual([
      `POST /api/tasks/${a.id}/${operation}`,
      "GET /api/tasks",
      "GET /api/cluster",
      `GET /api/tasks/${a.id}`,
    ]);
    expect(screen.getByRole("dialog", { name: "A" })).toBeTruthy();
  },
);

test("点击提交反馈中的“查看”，打开不在当前列表中的新任务", async () => {
  const fresh = { ...c, id: "e0123456-8910-4000-8000-000000000005", name: "E" };
  renderApp({
    tasks: server(
      () => [],
      () => [detail(fresh)],
      () => Response.json(fresh, { status: 201 }),
    ),
  });
  const form = within(screen.getByRole("region", { name: "提交任务" }));
  fireEvent.change(form.getByLabelText("名称"), { target: { value: "E" } });
  fireEvent.click(form.getByRole("button", { name: "提交" }));
  await form.findByText("已排队：总量不足，全局空闲 0 个");
  fireEvent.click(form.getByRole("button", { name: "查看" }));
  const drawer = await screen.findByRole("dialog", { name: "E" });
  await within(drawer).findByText(fresh.id);
});

function slots(node: string) {
  const panel = within(screen.getByRole("region", { name: "节点占用" }));
  const card = panel.getByRole("article", {
    name: (heading) => heading.startsWith(`${node} · `),
  });
  return within(card).getAllByRole("listitem");
}

const canceledB = ended(b, "CANCELED");

const occupied = occupy(
  occupy(freeCluster(["node-a", 4], ["node-b", 2]), "node-a", [0, 1, 2, 3], a),
  "node-b",
  [0, 1],
  b,
);

test("点击已占用的槽位打开占用它的任务，空闲槽位不可点击", async () => {
  const { requests } = renderApp({
    tasks: server(
      () => [],
      () => [runningA],
    ),
    cluster: async () =>
      Response.json(occupy(freeCluster(["node-a", 4]), "node-a", [1], a)),
  });
  await screen.findAllByRole("article");
  const [free, taken] = slots("node-a");
  expect(within(free).queryByRole("button")).toBeNull();
  fireEvent.click(free);
  fireEvent.click(
    within(taken).getByRole("button", { name: "槽位 1：A · a0123456" }),
  );
  const drawer = await screen.findByRole("dialog", { name: "A" });
  await within(drawer).findByText(a.id);
  expect(requests.filter((r) => r.startsWith("GET /api/tasks/"))).toEqual([
    `GET /api/tasks/${a.id}`,
  ]);
});

/** 每个槽位的底色；归属文字不变时，只有关联高亮会改变它。 */
function shades() {
  return ["node-a", "node-b"].flatMap((node) =>
    slots(node).map((slot) => getComputedStyle(slot).background),
  );
}

test("悬停在任务行上或打开详情时，高亮该任务占用的槽位", async () => {
  renderApp({
    tasks: server(
      () => [b, a],
      () => [runningA, runningB],
    ),
    cluster: async () => Response.json(occupied),
  });
  await screen.findByText("A · a0123456");
  await screen.findAllByRole("article");
  const plain = shades();
  const linkedA = (now: string[]) => now.map((shade, i) => shade !== plain[i]);
  const tr = screen.getByText("A · a0123456").closest("tr")!;
  fireEvent.mouseEnter(tr);
  expect(linkedA(shades())).toEqual([true, true, true, true, false, false]);
  fireEvent.mouseLeave(tr);
  expect(linkedA(shades())).toEqual(Array(6).fill(false));
  fireEvent.click(tr);
  await screen.findByRole("dialog", { name: "A" });
  expect(linkedA(shades())).toEqual([true, true, true, true, false, false]);
  // 打开 A 的同时悬停在 B 上，两者的槽位都高亮。
  fireEvent.mouseEnter(screen.getByText("B · b0123456").closest("tr")!);
  expect(linkedA(shades())).toEqual(Array(6).fill(true));
});

test("两项操作同时进行时打开详情，先结束的操作也刷新打开着的详情", async () => {
  const settle = new Map<string, () => void>();
  const { requests } = renderApp({
    tasks: server(
      () => [b, a],
      () => [runningA, runningB],
      (request) =>
        new Promise((resolve) => {
          const path = new URL(request.url).pathname;
          const respond = changes({ complete: completedA, cancel: canceledB });
          settle.set(path, () => resolve(respond(request)));
        }),
    ),
  });
  await screen.findByText("A · a0123456");
  fireEvent.click(row("A · a0123456").getByRole("button", { name: "完成" }));
  fireEvent.click(row("B · b0123456").getByRole("button", { name: "取消" }));
  fireEvent.click(await screen.findByRole("button", { name: "确认取消" }));
  await waitFor(() => expect(settle.size).toBe(2));
  fireEvent.click(screen.getByText("A · a0123456"));
  await within(await screen.findByRole("dialog")).findByText(a.id);
  const before = requests.length;
  settle.get(`/api/tasks/${a.id}/complete`)!();
  await waitFor(() =>
    expect(requests.slice(before)).toContain(`GET /api/tasks/${a.id}`),
  );
});
