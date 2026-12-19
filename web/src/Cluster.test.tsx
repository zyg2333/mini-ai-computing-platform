import {
  act,
  fireEvent,
  getDefaultNormalizer,
  screen,
  waitFor,
  within,
} from "@testing-library/react";
import { expect, test, vi } from "vitest";
import type { components } from "./api/schema";
import { emptyList, freeCluster, renderApp } from "./testApp";

type Cluster = components["schemas"]["Cluster"];

const trainId = "d4e5f6a7-8910-4000-8000-000000000001";

function occupy(
  cluster: Cluster,
  nodeName: string,
  slots: number[],
  task: { id: string; name: string },
): Cluster {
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

function nodeCard(name: string) {
  const panel = within(screen.getByRole("region", { name: "节点占用" }));
  return panel.getByRole("article", {
    name: (heading) => heading.startsWith(`${name} · `),
  });
}

function slotTexts(node: HTMLElement) {
  return within(node)
    .getAllByRole("listitem")
    .map((slot) => slot.textContent);
}

function overviewValue(label: string) {
  const overview = within(screen.getByRole("region", { name: "概览" }));
  return overview.getByText(label).nextElementSibling?.textContent;
}

test("按接口给出的拓扑显示节点、容量、空闲和槽位归属", async () => {
  const cluster = occupy(
    freeCluster(["gpu-1", 3], ["gpu-2", 1], ["gpu-3", 2]),
    "gpu-1",
    [0, 2],
    { id: trainId, name: "train-v1" },
  );
  renderApp({ cluster: async () => Response.json(cluster) });
  const panel = within(screen.getByRole("region", { name: "节点占用" }));
  await panel.findAllByRole("article");
  expect(panel.getAllByRole("article")).toHaveLength(3);
  expect(
    panel.getAllByRole("heading", { level: 3 }).map((h) => h.textContent),
  ).toEqual([
    "gpu-1 · 容量 3 · 空闲 1",
    "gpu-2 · 容量 1 · 空闲 1",
    "gpu-3 · 容量 2 · 空闲 2",
  ]);
  expect(slotTexts(nodeCard("gpu-1"))).toEqual([
    "train-v1 · d4e5f6a7",
    "",
    "train-v1 · d4e5f6a7",
  ]);
  expect(slotTexts(nodeCard("gpu-2"))).toEqual([""]);
  expect(slotTexts(nodeCard("gpu-3"))).toEqual(["", ""]);
  expect(overviewValue("总容量")).toBe("6");
  expect(overviewValue("全局空闲")).toBe("4");
  expect(overviewValue("单节点最多空闲")).toBe("2");
});

// jsdom 只计算 outline 简写，不展开为各个分属性。
function outlined(slot: HTMLElement) {
  const [width, style, color] = getComputedStyle(slot).outline.split(" ");
  return parseFloat(width) > 0 && style !== "none" && color !== "transparent";
}

test("换主、占用和归还的槽位都描边 3 秒，首次加载不描边", async () => {
  vi.useFakeTimers({
    toFake: ["setTimeout", "clearTimeout", "setInterval", "clearInterval"],
  });
  const task = { id: trainId, name: "train-v1" };
  const free = freeCluster(["node-a", 4], ["node-b", 2]);
  const old = { id: "a0123456-8910-4000-8000-000000000003", name: "old" };
  const evaluation = {
    id: "b0123456-8910-4000-8000-000000000002",
    name: "eval",
  };
  const initial = occupy(
    occupy(free, "node-a", [0], old),
    "node-b",
    [0],
    evaluation,
  );
  // node-a 槽位 0 换主、槽位 1 被占用、node-b 槽位 0 被归还，其余不变。
  const after = occupy(free, "node-a", [0, 1], task);
  let submitted = false;
  const clusterRequests: string[] = [];
  renderApp({
    cluster: async (request) => {
      clusterRequests.push(request.method);
      return Response.json(submitted ? after : initial);
    },
    tasks: async (request) => {
      if (request.method === "GET") return Response.json(emptyList);
      submitted = true;
      return Response.json(
        {
          id: trainId,
          name: "train-v1",
          requestedGpus: 2,
          status: "RUNNING",
          submittedAt: "2026-01-01T10:00:00Z",
          admittedAt: "2026-01-01T10:00:00Z",
          endedAt: null,
          placement: { nodeName: "node-a", slots: [0, 1] },
          queueReason: null,
          waitSeconds: 0,
        } satisfies components["schemas"]["Task"],
        { status: 201 },
      );
    },
  });
  await act(() => vi.advanceTimersByTimeAsync(50));
  const highlighted = () =>
    ["node-a", "node-b"].flatMap((name) =>
      within(nodeCard(name))
        .getAllByRole("listitem")
        .map((slot, index) => (outlined(slot) ? `${name}/${index}` : null))
        .filter(Boolean),
    );
  expect(slotTexts(nodeCard("node-a"))[0]).toBe("old · a0123456");
  expect(slotTexts(nodeCard("node-b"))[0]).toBe("eval · b0123456");
  expect(highlighted()).toEqual([]);

  const form = within(screen.getByRole("region", { name: "提交任务" }));
  fireEvent.change(form.getByLabelText("名称"), {
    target: { value: "train-v1" },
  });
  fireEvent.change(form.getByLabelText("申请 GPU 数"), {
    target: { value: "2" },
  });
  await act(async () => {
    fireEvent.click(form.getByRole("button", { name: "提交" }));
    await vi.advanceTimersByTimeAsync(50);
  });
  expect(clusterRequests).toEqual(["GET", "GET"]);
  expect(slotTexts(nodeCard("node-a"))).toEqual([
    "train-v1 · d4e5f6a7",
    "train-v1 · d4e5f6a7",
    "",
    "",
  ]);
  expect(slotTexts(nodeCard("node-b"))).toEqual(["", ""]);
  const changed = ["node-a/0", "node-a/1", "node-b/0"];
  expect(highlighted()).toEqual(changed);
  await act(() => vi.advanceTimersByTimeAsync(2900));
  expect(highlighted()).toEqual(changed);
  await act(() => vi.advanceTimersByTimeAsync(100));
  expect(highlighted()).toEqual([]);
});

test("节点占用首次加载失败时显示加载失败，概览中的容量和空闲为占位，重新加载只查询节点占用", async () => {
  let available = false;
  const { requests } = renderApp({
    cluster: async () => {
      if (!available) throw new TypeError("Failed to fetch");
      return Response.json(freeCluster(["node-a", 4], ["node-b", 2]));
    },
  });
  const panel = within(screen.getByRole("region", { name: "节点占用" }));
  await panel.findByText("加载失败");
  expect(overviewValue("总容量")).toBe("—");
  expect(overviewValue("全局空闲")).toBe("—");
  expect(overviewValue("单节点最多空闲")).toBe("—");
  await waitFor(() => expect(requests).toHaveLength(2));
  const beforeReload = requests.length;
  available = true;
  fireEvent.click(panel.getByRole("button", { name: "重新加载" }));
  await panel.findAllByRole("article");
  expect(panel.queryByText("加载失败")).toBeNull();
  expect(overviewValue("总容量")).toBe("6");
  expect(requests.slice(beforeReload)).toEqual(["GET /api/cluster"]);
});

test("节点卡片直接位于节点占用区块中，不嵌套在另一张卡片里", async () => {
  renderApp({});
  const region = screen.getByRole("region", { name: "节点占用" });
  const cards = await within(region).findAllByRole("article");
  expect(cards).toHaveLength(2);
  // 控制台用 Ant Design 的 Card 渲染各区块；只看祖先，节点卡片自身用什么组件不限。
  for (const card of cards) {
    expect(card.parentElement?.closest(".ant-card")).toBeNull();
  }
});

test("槽位中的任务名称保留连续空格，与任务表一致", async () => {
  const cluster = occupy(freeCluster(["node-a", 1]), "node-a", [0], {
    id: trainId,
    name: "A  B",
  });
  renderApp({ cluster: async () => Response.json(cluster) });
  await screen.findAllByRole("article");
  const name = within(nodeCard("node-a")).getByText("A  B", {
    normalizer: getDefaultNormalizer({ collapseWhitespace: false }),
  });
  // nowrap 和 normal 都会把连续空格合并成一个。
  expect(["pre", "pre-wrap", "break-spaces"]).toContain(
    getComputedStyle(name).whiteSpace,
  );
});
