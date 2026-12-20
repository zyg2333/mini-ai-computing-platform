import assert from "node:assert/strict";
import { execFileSync, spawn } from "node:child_process";
import { randomUUID } from "node:crypto";
import { constants, accessSync, mkdtempSync, rmSync, statSync } from "node:fs";
import { tmpdir } from "node:os";
import { join } from "node:path";
import { parseArgs } from "node:util";

const binary = ".local/bin/platform";
const webDir = "web/dist";
const interrupted = new AbortController();
for (const [signal, code] of Object.entries({ SIGHUP: 129, SIGINT: 130, SIGTERM: 143 })) {
  process.on(signal, () => {
    process.exitCode = code;
    interrupted.abort(new Error(signal));
  });
}

// 输出被提前关闭（如管道下游退出）时，也要走正常清理流程。
process.stdout.on("error", (error) => {
  process.exitCode ||= 1;
  interrupted.abort(error);
});

function ensureBuild() {
  try {
    accessSync(binary, constants.X_OK);
    if (statSync(join(webDir, "index.html")).isFile()) return;
  } catch (error) {
    if (!["ENOENT", "EACCES"].includes(error.code)) throw error;
  }
  execFileSync("make", ["build"], { stdio: "inherit" });
}

function platformAddress(child) {
  return new Promise((resolve, reject) => {
    let log = "";
    const timeout = setTimeout(() => reject(new Error("平台启动超时")), 10_000);
    function readAddress(chunk) {
      log += chunk;
      const match = log.match(/ addr=(127\.0\.0\.1:\d+) /);
      if (!match) return;
      clearTimeout(timeout);
      child.stderr.off("data", readAddress);
      resolve("http://" + match[1]);
    }
    child.stderr.setEncoding("utf8").on("data", readAddress);
    child.once("error", reject);
    child.once("close", () => {
      clearTimeout(timeout);
      reject(new Error("平台启动失败 " + log.trim()));
    });
  });
}

async function runIsolated(scenario) {
  interrupted.signal.throwIfAborted();
  const dir = mkdtempSync(join(tmpdir(), "platform-demo-"));
  try {
    const child = spawn(binary, ["--addr", "127.0.0.1:0", "--db", join(dir, "platform.db"), "--web-dir", webDir], {
      stdio: ["ignore", "ignore", "pipe"],
      signal: interrupted.signal,
    });
    const closed = new Promise((resolve) => child.once("close", resolve));
    try {
      await run(await platformAddress(child), scenario);
    } finally {
      child.kill();
      await closed;
    }
  } finally {
    rmSync(dir, { recursive: true, force: true });
  }
}

async function request(url, path, method = "GET", body) {
  const response = await fetch(new URL("/api/" + path, url), {
    method,
    redirect: "error",
    signal: AbortSignal.any([interrupted.signal, AbortSignal.timeout(5000)]),
    headers: body && { "Content-Type": "application/json" },
    body: JSON.stringify(body),
  });
  const data = await response.json().catch((cause) => {
    if (cause instanceof SyntaxError) return null;
    throw new Error(`${method} ${path} HTTP ${response.status} 读取响应失败`, { cause });
  });
  if (!data || typeof data !== "object" || Array.isArray(data)) {
    throw new Error(`${method} ${path} HTTP ${response.status} 未返回有效的 JSON 对象`);
  }
  if (method === "GET" && !response.ok) {
    throw new Error(`GET ${path} HTTP ${response.status} ${data.code}`);
  }
  return { status: response.status, data };
}

async function checkEmptyPlatform(url) {
  const { data: system } = await request(url, "system");
  const { data: cluster } = await request(url, "cluster");
  const { data: tasks } = await request(url, "tasks");
  if (tasks.total !== 0) throw new Error(`需要空库，当前任务总数为 ${tasks.total}`);
  const topology = cluster.nodes.map((n) => `${n.name}:${n.capacity}`).join(",");
  if (topology !== "node-a:4,node-b:2") {
    throw new Error(`需要默认拓扑 node-a:4,node-b:2，当前为 ${topology}`);
  }
  const { mode, queuePolicy, placement } = system;
  if (mode !== "sim" || queuePolicy !== "runnable-first" || placement !== "best-fit") {
    throw new Error(
      `需要模拟模式和默认策略 runnable-first + best-fit，当前为 ${mode} ${queuePolicy} + ${placement}`,
    );
  }
}

function running(nodeName, ...slots) {
  return { status: "RUNNING", placement: { nodeName, slots }, queueReason: null };
}

function queued(kind, totalFree, maxNodeFree) {
  return { status: "QUEUED", placement: null, queueReason: { kind, totalFree, maxNodeFree } };
}

const completed = { status: "COMPLETED", placement: null, queueReason: null };
const canceled = { status: "CANCELED", placement: null, queueReason: null };

function state({ a, b }, tasks) {
  return {
    totalFree: a + b,
    maxNodeFree: Math.max(a, b),
    free: { "node-a": a, "node-b": b },
    tasks,
    total: Object.keys(tasks).length,
  };
}

function display(result, { totalFree, free, maxNodeFree, tasks, total }) {
  const labels = Object.entries(tasks).map(([name, { status, placement, queueReason }]) => {
    let label = `${name}=${status}`;
    if (placement) label += `@${placement.nodeName}[${placement.slots}]`;
    if (queueReason) label += `(${queueReason.kind})`;
    return label;
  });
  const response = Object.entries(result)
    .map(([key, value]) => `${key}=${value}`)
    .join(" ");
  return `${response} ${total}项 ${labels.join(" ")} 空闲=${totalFree}(node-a=${free["node-a"]},node-b=${free["node-b"]},单节点最多=${maxNodeFree})`;
}

function taskState({ status, placement, queueReason }) {
  return { status, placement, queueReason };
}

// 列表中的任务放置与集群中的槽位归属必须同时符合预期。
function checkSlots(nodes, tasks, ids) {
  for (const node of nodes) {
    const slots = Array.from({ length: node.capacity }, (_, index) => ({ index, taskId: null, taskName: null }));
    for (const [name, { placement }] of Object.entries(tasks)) {
      if (placement?.nodeName !== node.name) continue;
      for (const index of placement.slots) slots[index] = { index, taskId: ids.get(name), taskName: name };
    }
    assert.deepEqual(node.slots, slots);
  }
}

async function observe(url, includeDetails) {
  const { data: list } = await request(url, "tasks?order=asc");
  const { data: cluster } = await request(url, "cluster");
  const details = [];
  if (includeDetails) {
    for (const { id } of list.items) {
      const { data } = await request(url, `tasks/${id}`);
      details.push(data);
    }
  }
  const actual = {
    totalFree: cluster.totalFree,
    maxNodeFree: cluster.maxNodeFree,
    free: Object.fromEntries(cluster.nodes.map((node) => [node.name, node.free])),
    tasks: Object.fromEntries(list.items.map((task) => [task.name, taskState(task)])),
    total: list.total,
  };
  return { list, cluster, details, actual };
}

async function run(url, scenario) {
  // 构建保留原代理环境。即使 Node 启用了 --use-env-proxy，演示请求也直连平台。
  process.env.no_proxy = "*";
  await checkEmptyPlatform(url);
  const ids = new Map();

  async function step(label, path, body, expected, expectedState) {
    const prefix = `${label} | 预期 ${display(expected, expectedState)} | 实际`;
    // AC-05 重复操作和 AC-06 非法请求前后都没有排队任务，等待时长已固定。
    // 比较完整快照，连同结束时间和事件历史一起核对。
    const unchanged = expected.changed === false || expected.status >= 400;
    let before, response, snapshot;
    try {
      if (unchanged) before = await observe(url, true);
      response = await request(url, path, "POST", body);
      snapshot = await observe(url, unchanged);
    } catch (cause) {
      const status = response ? `status=${response.status} 查询失败` : "请求失败";
      throw new Error(`${prefix} ${status}`, { cause });
    }
    const { status, data } = response;
    const { list, cluster, actual } = snapshot;
    const result = { status };
    let task;
    if (status === 201) {
      task = data;
      ids.set(task.name, task.id);
    } else if (status === 200) {
      task = data.task;
      result.changed = data.changed;
    } else if (status >= 400) {
      result.code = data.code;
      if (status === 400) result.field = data.details?.field;
    }
    if (task) result.name = task.name;

    console.log(prefix, display(result, actual));
    assert.deepEqual(result, expected);
    assert.deepEqual(actual, expectedState);
    const counts = { QUEUED: 0, RUNNING: 0, CANCELING: 0, COMPLETED: 0, CANCELED: 0, FAILED: 0 };
    for (const task of Object.values(expectedState.tasks)) counts[task.status]++;
    assert.deepEqual(list.statusCounts, counts);
    if (before) assert.deepEqual(snapshot, before);
    assert.deepEqual(
      list.items.map(({ name, id }) => [name, id]),
      [...ids],
    );
    if (task) {
      assert.equal(task.id, ids.get(task.name));
      assert.deepEqual(taskState(task), expectedState.tasks[task.name]);
      if (expected.changed !== undefined) {
        assert.deepEqual(task, list.items.find((item) => item.id === task.id));
      }
    }
    checkSlots(cluster.nodes, expectedState.tasks, ids);
  }

  function submit(label, name, requestedGpus, after) {
    return step(
      `${label} 提交 ${name} (${requestedGpus} GPU)`,
      "tasks",
      { name, requestedGpus },
      { status: 201, name },
      after,
    );
  }

  function change(label, name, operation, changed, after) {
    return step(label, `tasks/${ids.get(name)}/${operation}`, undefined, { status: 200, changed, name }, after);
  }

  if (scenario === "fragmented") {
    const T1 = running("node-b", 0, 1);
    const T2 = running("node-a", 0, 1);
    const T3 = running("node-a", 2, 3);
    await submit("碎片-01", "T1", 2, state({ a: 4, b: 0 }, { T1 }));
    await submit("碎片-02", "T2", 2, state({ a: 2, b: 0 }, { T1, T2 }));
    await submit("碎片-03", "T3", 2, state({ a: 0, b: 0 }, { T1, T2, T3 }));
    await change("碎片-04 完成 T1", "T1", "complete", true, state({ a: 0, b: 2 }, { T1: completed, T2, T3 }));
    const remaining = { T1: completed, T2: completed, T3 };
    await change("碎片-05 完成 T2", "T2", "complete", true, state({ a: 2, b: 2 }, remaining));
    await submit("碎片-06", "X", 4, state({ a: 2, b: 2 }, { ...remaining, X: queued("FRAGMENTED", 4, 2) }));
    return;
  }

  const A = running("node-a", 0, 1, 2, 3);
  const B = running("node-b", 0, 1);
  await submit("AC-01", "A", 4, state({ a: 0, b: 2 }, { A }));
  await submit("AC-02", "B", 2, state({ a: 0, b: 0 }, { A, B }));
  await submit("AC-03", "C", 1, state({ a: 0, b: 0 }, { A, B, C: queued("INSUFFICIENT_TOTAL", 0, null) }));

  const admitted = state({ a: 3, b: 0 }, { A: completed, B, C: running("node-a", 0) });
  const final = state({ a: 4, b: 0 }, { A: completed, B, C: canceled });
  await change("AC-04 完成 A", "A", "complete", true, admitted);
  await change("AC-05 重复完成 A", "A", "complete", false, admitted);
  await change("AC-05 取消 C", "C", "cancel", true, final);
  await change("AC-05 重复取消 C", "C", "cancel", false, final);

  await step(
    "AC-06 申请 0 个 GPU",
    "tasks",
    { name: "D", requestedGpus: 0 },
    { status: 400, code: "INVALID_ARGUMENT", field: "requestedGpus" },
    final,
  );
  let missing = randomUUID();
  while ([...ids.values()].includes(missing)) missing = randomUUID();
  const notFound = { status: 404, code: "TASK_NOT_FOUND" };
  await step("AC-06 完成不存在的任务", `tasks/${missing}/complete`, undefined, notFound, final);
  await step("AC-06 取消不存在的任务", `tasks/${missing}/cancel`, undefined, notFound, final);
}

async function main() {
  const {
    values: { url, scenario },
  } = parseArgs({
    options: { url: { type: "string" }, scenario: { type: "string" } },
  });
  if (url !== undefined) {
    if (scenario !== undefined && scenario !== "fragmented") throw new Error("未知场景 " + scenario);
    const address = new URL(url);
    if (!["http:", "https:"].includes(address.protocol) || address.href !== address.origin + "/") {
      throw new Error("--url 请提供平台根地址，例如 http://127.0.0.1:8080");
    }
    return run(url, scenario);
  }
  if (scenario !== undefined) throw new Error("--scenario fragmented 需配合 --url 使用");
  ensureBuild();
  await runIsolated();
  await runIsolated("fragmented");
}

main().catch((error) => {
  const messages = [];
  for (let current = error; current; current = current.cause) {
    messages.push(current.message || current.code);
  }
  console.error("演示失败", messages.filter(Boolean).join(" "));
  process.exitCode ||= 1;
});
