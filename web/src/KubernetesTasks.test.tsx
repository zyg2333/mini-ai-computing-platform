import { fireEvent, screen, waitFor, within } from "@testing-library/react";
import { expect, test, vi } from "vitest";
import { createApiClient } from "./api/client";
import type { components } from "./api/schema";
import {
  overviewValue,
  quotaCluster,
  queryTaskPage,
  renderApp,
  systemInfo,
  taskPage,
  taskRow,
} from "./testApp";

type Task = components["schemas"]["Task"];

const unconfirmed = {
  round: null,
  jobName: null,
  jobUid: null,
  podPhase: null,
  podNode: null,
  observedAt: null,
  failureReason: null,
};

const admitted: Task = {
  id: "a0123456-8910-4000-8000-000000000001",
  name: "A",
  requestedGpus: 4,
  status: "RUNNING",
  submittedAt: "2026-01-01T10:00:00Z",
  admittedAt: "2026-01-01T10:00:00Z",
  endedAt: null,
  placement: null,
  execution: {
    ...unconfirmed,
    round: 1,
    jobName: "mini-ai-ta0123456-8910-4000-8000-000000000001-r1",
  },
  queueReason: null,
  waitSeconds: 0,
};
const admissionEvents: components["schemas"]["TaskEvent"][] = [
  {
    kind: "SUBMITTED",
    occurredAt: admitted.submittedAt,
    details: { name: admitted.name, requestedGpus: admitted.requestedGpus },
  },
  {
    kind: "ADMITTED",
    occurredAt: admitted.admittedAt!,
    details: { round: 1, gpus: admitted.requestedGpus },
  },
];
const queued: Task = {
  ...admitted,
  id: "b0123456-8910-4000-8000-000000000002",
  name: "B",
  status: "QUEUED",
  requestedGpus: 5,
  admittedAt: null,
  execution: unconfirmed,
  queueReason: {
    kind: "INSUFFICIENT_TOTAL",
    totalFree: 6,
    maxNodeFree: null,
    maxNodeAllocatable: 4,
  },
};

const system = async () => Response.json(systemInfo({ mode: "k8s" }));
const cluster = async () =>
  Response.json(
    quotaCluster(
      [
        ["n1", 4, true],
        ["n2", 4, true],
        ["n3", 2, true],
      ],
      { admitted: 4 },
    ),
  );

test("放行后显示任务数和额度，区分放行与 Job 确认，详情按轮次说明额度", async () => {
  renderApp({
    system,
    cluster,
    tasks: async (req) =>
      Response.json(
        req.url.endsWith(admitted.id)
          ? { ...admitted, events: admissionEvents }
          : taskPage(admitted, queued),
      ),
  });
  await screen.findByText("A · a0123456");
  expect(overviewValue("已放行任务").textContent).toBe("1");
  expect(overviewValue("已放行额度").textContent).toBe("4");
  const a = taskRow("A · a0123456");
  expect(a.getByText("已放行")).toBeTruthy();
  expect(a.getByText("Job 尚未确认")).toBeTruthy();
  expect(
    taskRow("B · b0123456").getByText(
      "总量不足，剩余额度 6 个 GPU，最大单节点可分配量 4 个 GPU",
    ),
  ).toBeTruthy();
  expect(screen.queryByText(/全局空闲|单节点最多空闲|RUNNING/)).toBeNull();
  fireEvent.click(a.getByText("A · a0123456"));
  const detail = within(await screen.findByRole("dialog"));
  expect(await detail.findByText("第 1 轮，取得 4 个 GPU 额度")).toBeTruthy();
  expect(detail.getByText("已放行")).toBeTruthy();
  expect(detail.getByText("Job 尚未确认")).toBeTruthy();
});

test("Kubernetes 模式所有状态禁用完成并提示原因，筛选显示取消中和失败的数量", async () => {
  const history = (name: string, status: Task["status"]): Task => ({
    ...admitted,
    id: name + admitted.id.slice(1),
    name,
    status,
    endedAt: status === "CANCELING" ? null : admitted.submittedAt,
  });
  const tasks = [
    admitted,
    queued,
    history("c", "CANCELING"),
    history("d", "COMPLETED"),
    history("e", "FAILED"),
    history("f", "CANCELED"),
  ];
  const { requests } = renderApp({
    system,
    cluster,
    tasks: async (req) =>
      Response.json(queryTaskPage(new URL(req.url).searchParams, tasks)),
  });
  await screen.findByText("A · a0123456");
  const buttons = screen.getAllByRole<HTMLButtonElement>("button", {
    name: "完成",
  });
  expect(buttons).toHaveLength(6);
  for (const button of buttons) {
    expect(button.disabled).toBe(true);
    fireEvent.click(button);
  }
  expect(requests.some((r) => r.endsWith("/complete"))).toBe(false);
  fireEvent.mouseEnter(buttons[0].parentElement!);
  expect(
    await screen.findByText("Kubernetes 模式下任务由集群结束"),
  ).toBeTruthy();
  const filters = within(screen.getByRole("group", { name: "按状态筛选" }));
  expect(filters.getByText("已放行 1")).toBeTruthy();
  fireEvent.click(filters.getByText("取消中 1"));
  await waitFor(() => expect(screen.queryByText("A · a0123456")).toBeNull());
  expect(taskRow("c · c0123456").getAllByText("取消中")).toHaveLength(2);
  fireEvent.click(filters.getByText("失败 1"));
  await screen.findByText("e · e0123456");
  expect(taskRow("e · e0123456").getByText("失败")).toBeTruthy();
});

test.each([true, false])(
  "取消已放行任务后提示清理中并禁用按钮，changed=%s",
  async (changed) => {
    const canceling: Task = { ...admitted, status: "CANCELING" };
    let posted = false;
    renderApp({
      system,
      cluster,
      tasks: async (req) => {
        if (req.method === "POST") {
          posted = true;
          return Response.json({ changed, task: canceling }, { status: 202 });
        }
        if (req.url.endsWith(admitted.id))
          return Response.json({
            ...canceling,
            events: [
              ...admissionEvents,
              {
                kind: "CANCEL_REQUESTED",
                occurredAt: admitted.admittedAt,
                details: {},
              },
            ],
          });
        return Response.json(taskPage(posted ? canceling : admitted));
      },
    });
    fireEvent.click(await screen.findByRole("button", { name: "取消" }));
    fireEvent.click(await screen.findByRole("button", { name: "确认取消" }));
    await screen.findByText("已接受取消，正在清理集群对象");
    const button = await screen.findByRole<HTMLButtonElement>("button", {
      name: "取消中",
    });
    expect(button.disabled).toBe(true);
    expect(overviewValue("已放行额度").textContent).toBe("4");
    fireEvent.click(screen.getByRole("button", { name: "A · a0123456" }));
    const detail = within(await screen.findByRole("dialog"));
    await detail.findByText("取消请求");
    const events = detail.getAllByRole("listitem");
    expect(events.map((e) => e.querySelector("strong")?.textContent)).toEqual([
      "提交",
      "放行",
      "取消请求",
    ]);
    expect(detail.getByText("取消中")).toBeTruthy();
  },
);

test("排队任务同步取消后提示已取消", async () => {
  let task = queued;
  renderApp({
    system,
    cluster,
    tasks: async (req) => {
      if (req.method === "POST") {
        task = {
          ...queued,
          status: "CANCELED",
          endedAt: queued.submittedAt,
          queueReason: null,
        };
        return Response.json({ changed: true, task });
      }
      return Response.json(taskPage(task));
    },
  });
  fireEvent.click(await screen.findByRole("button", { name: "取消" }));
  fireEvent.click(await screen.findByRole("button", { name: "确认取消" }));
  await screen.findByText("已取消 B");
  await screen.findByText("已取消");
});

test("提交结果说明额度已放行和 Job 尚未确认", async () => {
  renderApp({
    system,
    cluster,
    tasks: async (req) =>
      Response.json(req.method === "POST" ? admitted : taskPage()),
  });
  const form = within(screen.getByRole("region", { name: "提交任务" }));
  fireEvent.change(form.getByLabelText("名称"), { target: { value: "A" } });
  fireEvent.change(form.getByLabelText("申请 GPU 数"), {
    target: { value: "4" },
  });
  fireEvent.click(form.getByRole("button", { name: "提交" }));
  expect(await form.findByText("已放行 A · Job 尚未确认")).toBeTruthy();
});

test("只有任务列表返回时，无槽位的已放行任务也不能手动完成", async () => {
  const unavailable = async () => {
    throw new TypeError("Failed to fetch");
  };
  renderApp({
    system: unavailable,
    cluster: unavailable,
    tasks: async (req) =>
      Response.json(queryTaskPage(new URL(req.url).searchParams, [admitted])),
  });
  await screen.findByText("A · a0123456");
  const row = taskRow("A · a0123456");
  expect(
    row.getByRole<HTMLButtonElement>("button", { name: "完成" }).disabled,
  ).toBe(true);
  expect(row.getByText("已放行")).toBeTruthy();
  fireEvent.click(screen.getByText("失败 0"));
  await waitFor(() => expect(screen.queryByText("A · a0123456")).toBeNull());
  expect(
    screen.getByRole("button", { name: "失败 0", pressed: true }),
  ).toBeTruthy();
  expect(screen.queryByText(/全局空闲|单节点最多空闲/)).toBeNull();
});

const large = "9223372036854775807";
const withoutNodes = {
  ...queued,
  queueReason: {
    ...queued.queueReason!,
    totalFree: 0,
    maxNodeAllocatable: 0,
  },
};

function largeRequestResponse(response: unknown, status = 200) {
  return new Response(
    JSON.stringify(response).replaceAll(
      '"requestedGpus":5',
      '"requestedGpus":' + large,
    ),
    { status, headers: { "Content-Type": "application/json" } },
  );
}

test("提交和取消的响应保留 int64 申请量的原文", async () => {
  const api = createApiClient(async (req) =>
    req.url.endsWith("/cancel")
      ? largeRequestResponse({
          changed: true,
          task: {
            ...withoutNodes,
            status: "CANCELED",
            queueReason: null,
            endedAt: withoutNodes.submittedAt,
          },
        })
      : largeRequestResponse(withoutNodes, 201),
  );
  const submitted = await api.submitTask({ name: "B", requestedGpus: large });
  const canceled = await api.changeTask({
    id: submitted.id,
    operation: "cancel",
  });
  expect([submitted.requestedGpus, canceled.task.requestedGpus]).toEqual([
    large,
    large,
  ]);
});

function renderLargeRequest() {
  const task = withoutNodes;
  renderApp({
    system,
    cluster: async () => Response.json(quotaCluster([])),
    tasks: async (req) => {
      const response = req.url.endsWith(task.id)
        ? {
            ...task,
            events: [
              {
                kind: "SUBMITTED",
                occurredAt: task.submittedAt,
                details: { name: "B", requestedGpus: 5 },
              },
            ],
          }
        : taskPage(task);
      return largeRequestResponse(response);
    },
  });
}

test("没有合格节点时，列表、详情和提交事件保留 int64 申请量的原文", async () => {
  renderLargeRequest();
  const open = await screen.findByText("B · b0123456");
  expect(taskRow("B · b0123456").getByText(large)).toBeTruthy();
  fireEvent.click(open);
  const detail = within(await screen.findByRole("dialog"));
  expect(await detail.findByText(large + " GPU")).toBeTruthy();
  expect(detail.getByText("B，申请 " + large + " 个 GPU")).toBeTruthy();
});

test("浏览器不能提供数字原文时，提示不会被拼成 GPU 数量", async () => {
  const parse = JSON.parse;
  vi.stubGlobal("JSON", {
    stringify: JSON.stringify,
    parse(text: string, reviver?: (key: string, value: unknown) => unknown) {
      return parse(text, reviver && ((key, value) => reviver(key, value)));
    },
  });
  renderLargeRequest();
  const open = await screen.findByText("B · b0123456");
  fireEvent.click(open);
  const detail = within(await screen.findByRole("dialog"));
  const warning = "申请量超出浏览器精确显示范围";
  expect(await detail.findByText(warning)).toBeTruthy();
  expect(detail.getByText("B，" + warning)).toBeTruthy();
  expect(taskRow("B · b0123456").getByText(warning)).toBeTruthy();
});

test("已确认 Job 的执行标签随 Pod 阶段变化，任务仍显示已放行", async () => {
  const stages = [
    [null, "等待 Pod"],
    ["Pending", "Pod Pending"],
    ["Running", "Pod Running"],
    ["Succeeded", "Succeeded"],
    ["Failed", "Failed"],
  ] as const;
  const tasks = stages.map(([podPhase], index) => ({
    ...admitted,
    id: admitted.id.slice(0, -1) + index,
    name: "task" + index,
    execution: { ...admitted.execution!, jobUid: "uid-" + index, podPhase },
  }));
  renderApp({
    system,
    cluster,
    tasks: async () => Response.json(taskPage(...tasks)),
  });
  await screen.findByText("task0 · a0123456");
  stages.forEach(([, label], index) => {
    const row = taskRow("task" + index + " · a0123456");
    expect(row.getByText("已放行")).toBeTruthy();
    expect(row.getByText(label)).toBeTruthy();
  });
});

test("详情显示执行信息和容器实际启动时间，事件按写入顺序展示", async () => {
  const observedAt = "2026-01-01T10:00:09Z";
  const startedAt = "2026-01-01T10:00:04Z";
  const running = {
    ...admitted,
    execution: {
      ...admitted.execution!,
      jobUid: "demo-uid",
      podPhase: "Running",
      podNode: "node-x",
      observedAt,
    },
  };
  const detail = {
    ...running,
    events: [
      {
        kind: "SUBMITTED",
        occurredAt: admitted.submittedAt,
        details: { name: "A", requestedGpus: 4 },
      },
      {
        kind: "ADMITTED",
        occurredAt: admitted.admittedAt,
        details: { round: 1, gpus: 4 },
      },
      {
        kind: "JOB_CREATED",
        occurredAt: observedAt,
        details: { jobUid: "demo-uid" },
      },
      {
        kind: "POD_STARTED",
        occurredAt: startedAt,
        details: { nodeName: "node-x" },
      },
    ],
  };
  renderApp({
    system,
    cluster,
    tasks: async (req) =>
      Response.json(req.url.endsWith(admitted.id) ? detail : taskPage(running)),
  });
  fireEvent.click(await screen.findByText("A · a0123456"));
  const drawer = within(await screen.findByRole("dialog"));
  const info = within(await drawer.findByRole("region", { name: "执行信息" }));
  for (const value of [
    running.execution.jobName!,
    "demo-uid",
    "Running",
    "node-x",
    new Date(observedAt).toLocaleString(),
  ]) {
    expect(info.getByText(value)).toBeTruthy();
  }
  const events = drawer.getAllByRole("listitem");
  expect(events.map((e) => e.querySelector("strong")?.textContent)).toEqual([
    "提交",
    "放行",
    "Job 已创建",
    "Pod 开始运行",
  ]);
  expect(events[2].textContent).toContain("demo-uid");
  expect(events[3].textContent).toContain("node-x");
  expect(events[3].querySelector("time")?.dateTime).toBe(startedAt);
});

test("失败任务在列表和详情显示失败，详情给出 Job 原因与归还额度", async () => {
  const endedAt = "2026-01-01T10:02:00Z";
  const failed: Task = {
    ...admitted,
    status: "FAILED",
    endedAt,
    execution: {
      ...admitted.execution!,
      jobUid: "job-A",
      podPhase: "Pending",
      failureReason: "DeadlineExceeded",
      observedAt: endedAt,
    },
  };
  const detail: components["schemas"]["TaskDetail"] = {
    ...failed,
    events: [
      {
        kind: "SUBMITTED",
        occurredAt: failed.submittedAt,
        details: { name: "A", requestedGpus: 4 },
      },
      {
        kind: "ADMITTED",
        occurredAt: failed.admittedAt!,
        details: { round: 1, gpus: 4 },
      },
      {
        kind: "JOB_CREATED",
        occurredAt: failed.submittedAt,
        details: { jobUid: "job-A" },
      },
      {
        kind: "FAILED",
        occurredAt: endedAt,
        details: {
          reason: "DeadlineExceeded",
          released: { round: 1, gpus: 4 },
        },
      },
    ],
  };
  renderApp({
    system,
    cluster: async () => Response.json(quotaCluster([["gpu", 4, true]])),
    tasks: async (req) =>
      Response.json(req.url.endsWith(failed.id) ? detail : taskPage(failed)),
  });
  const open = await screen.findByText("A · a0123456");
  expect(taskRow("A · a0123456").getByText("失败")).toBeTruthy();
  fireEvent.click(open);
  const drawer = within(await screen.findByRole("dialog"));
  const info = within(await drawer.findByRole("region", { name: "执行信息" }));
  expect(info.getByText("失败原因")).toBeTruthy();
  expect(info.getByText("DeadlineExceeded")).toBeTruthy();
  expect(drawer.getAllByText("失败")).toHaveLength(2);
  const end = within(drawer.getAllByRole("listitem")[3]);
  expect(end.getByText("第 1 轮，归还 4 个 GPU 额度")).toBeTruthy();
});
