import { screen, within } from "@testing-library/react";
import { expect, test } from "vitest";
import {
  isDimmed,
  overviewValue,
  quotaCluster,
  renderApp,
  startPollingClock,
  systemInfo,
} from "./testApp";

const kubernetes = async () => Response.json(systemInfo({ mode: "k8s" }));

function overviewLabels() {
  const overview = screen.getByRole("region", { name: "概览" });
  return Array.from(overview.querySelectorAll("dt"), (dt) => dt.textContent);
}

function nodeRows() {
  const region = within(screen.getByRole("region", { name: "节点" }));
  return region
    .getAllByRole("row")
    .slice(1)
    .map((row) =>
      within(row)
        .getAllByRole("cell")
        .map((cell) => cell.textContent),
    );
}

test("Kubernetes 模式的资源视图为额度汇总加节点表格，并给出观测时间", async () => {
  const advance = startPollingClock();
  renderApp({
    system: kubernetes,
    cluster: async () =>
      Response.json(
        quotaCluster([
          ["gpu-2", 2, true],
          ["gpu-4", 4, true],
          ["gpu-down", 1, false],
          ["gpu-empty", 0, true],
        ]),
      ),
  });
  await advance();
  expect(overviewLabels()).toEqual([
    "可分配总量",
    "已放行额度",
    "剩余额度",
    "最大单节点可分配",
    "已放行任务",
    "排队",
  ]);
  expect(overviewValue("可分配总量").textContent).toBe("6");
  expect(overviewValue("已放行额度").textContent).toBe("0");
  expect(overviewValue("剩余额度").textContent).toBe("6");
  expect(overviewValue("最大单节点可分配").textContent).toBe("4");

  const region = within(screen.getByRole("region", { name: "节点" }));
  expect(
    region.getAllByRole("columnheader").map((th) => th.textContent),
  ).toEqual(["节点", "Ready", "可分配 GPU", "合格"]);
  expect(nodeRows()).toEqual([
    ["gpu-2", "Ready", "2", "是"],
    ["gpu-4", "Ready", "4", "是"],
    ["gpu-down", "NotReady", "1", "否"],
    ["gpu-empty", "Ready", "0", "否"],
  ]);
  expect(region.getByText("观测于 09:04:58")).toBeTruthy();
  // 槽位网格只属于模拟模式。
  expect(screen.queryByRole("region", { name: "节点占用" })).toBeNull();
  expect(screen.queryByText("总容量")).toBeNull();
});

test("Kubernetes 模式下放置规则显示为由集群选择", async () => {
  renderApp({ system: kubernetes });
  await screen.findByText("已连接");
  const settings = screen.getByRole("list", { name: "启动设置" });
  expect(
    Array.from(settings.querySelectorAll("li"), (item) => item.textContent),
  ).toEqual(["Kubernetes 模式", "可运行优先", "由集群选择"]);
});

test("节点 Ready 状态或可分配量变化后，下一轮轮询更新额度和节点表格", async () => {
  const advance = startPollingClock();
  let cluster = quotaCluster([
    ["gpu-2", 2, true],
    ["gpu-4", 4, true],
  ]);
  renderApp({
    system: kubernetes,
    cluster: async () => Response.json(cluster),
  });
  await advance();
  expect(overviewValue("可分配总量").textContent).toBe("6");

  cluster = quotaCluster(
    [
      ["gpu-2", 3, true],
      ["gpu-4", 4, false],
    ],
    { observedAt: new Date(2026, 0, 1, 9, 5, 6).toISOString() },
  );
  await advance(5000);
  expect(overviewValue("可分配总量").textContent).toBe("3");
  expect(overviewValue("剩余额度").textContent).toBe("3");
  expect(overviewValue("最大单节点可分配").textContent).toBe("3");
  expect(nodeRows()).toEqual([
    ["gpu-2", "Ready", "3", "是"],
    ["gpu-4", "NotReady", "4", "否"],
  ]);
  expect(screen.getByText("观测于 09:05:06")).toBeTruthy();
});

test("观测时间不在当天时带上日期", async () => {
  const advance = startPollingClock();
  renderApp({
    system: kubernetes,
    cluster: async () =>
      Response.json(
        quotaCluster([["gpu-4", 4, true]], {
          observedAt: new Date(2025, 11, 31, 23, 59, 1).toISOString(),
        }),
      ),
  });
  await advance();
  expect(screen.getByText("观测于 2025-12-31 23:59:01")).toBeTruthy();
});

test("没有带 GPU 节点标签的节点时额度为 0，表格说明未观测到节点", async () => {
  const advance = startPollingClock();
  renderApp({
    system: kubernetes,
    cluster: async () => Response.json(quotaCluster([])),
  });
  await advance();
  expect(overviewValue("可分配总量").textContent).toBe("0");
  expect(overviewValue("最大单节点可分配").textContent).toBe("0");
  const region = within(screen.getByRole("region", { name: "节点" }));
  expect(region.getByText("未观测到 GPU 节点")).toBeTruthy();
});

test("资源视图刷新失败时保留并调暗旧的额度和节点", async () => {
  const advance = startPollingClock();
  let available = true;
  renderApp({
    system: kubernetes,
    cluster: async () => {
      if (!available) throw new TypeError("Failed to fetch");
      return Response.json(quotaCluster([["gpu-4", 4, true]]));
    },
  });
  await advance();
  available = false;
  await advance(5000);
  const region = within(screen.getByRole("region", { name: "节点" }));
  expect(region.getByText("未能更新，以下为 09:05:03 的数据")).toBeTruthy();
  expect(isDimmed(region.getByRole("table"))).toBe(true);
  expect(isDimmed(region.getByText("观测于 09:04:58"))).toBe(true);
  expect(isDimmed(overviewValue("可分配总量"))).toBe(true);
  expect(overviewValue("可分配总量").textContent).toBe("4");
});

test("Kubernetes 模式首次加载资源视图前，额度显示占位", async () => {
  const advance = startPollingClock();
  renderApp({
    system: kubernetes,
    cluster: async () => {
      throw new TypeError("Failed to fetch");
    },
  });
  await advance();
  expect(overviewValue("可分配总量").textContent).toBe("—");
  const region = within(screen.getByRole("region", { name: "节点" }));
  expect(region.getByText("加载失败")).toBeTruthy();
  expect(region.queryByRole("table")).toBeNull();
});

test("模拟模式的概览、节点占用和启动设置保持不变", async () => {
  const advance = startPollingClock();
  renderApp({});
  await advance();
  expect(overviewLabels()).toEqual([
    "总容量",
    "全局空闲",
    "单节点最多空闲",
    "运行",
    "排队",
  ]);
  expect(screen.getByRole("region", { name: "节点占用" })).toBeTruthy();
  expect(screen.queryByRole("region", { name: "节点" })).toBeNull();
  const settings = screen.getByRole("list", { name: "启动设置" });
  expect(
    Array.from(settings.querySelectorAll("li"), (item) => item.textContent),
  ).toEqual(["模拟模式", "可运行优先", "Best Fit"]);
});

test("执行模式以系统信息为准，资源数据形态不符时不沿用旧视图", async () => {
  const advance = startPollingClock();
  let mode: "k8s" | "sim" = "k8s";
  let clusterAvailable = true;
  renderApp({
    system: async () => Response.json(systemInfo({ mode })),
    cluster: async () => {
      if (!clusterAvailable) throw new TypeError("Failed to fetch");
      return Response.json(quotaCluster([["gpu-4", 4, true]]));
    },
  });
  await advance();
  expect(screen.getByRole("region", { name: "节点" })).toBeTruthy();

  // 平台以模拟模式重启，资源视图的刷新恰好失败。
  mode = "sim";
  clusterAvailable = false;
  await advance(5000);
  const settings = screen.getByRole("list", { name: "启动设置" });
  expect(settings.querySelector("li")?.textContent).toBe("模拟模式");
  expect(overviewLabels()).toEqual([
    "总容量",
    "全局空闲",
    "单节点最多空闲",
    "运行",
    "排队",
  ]);
  expect(overviewValue("总容量").textContent).toBe("—");
  expect(screen.queryByRole("region", { name: "节点" })).toBeNull();
  expect(screen.getByRole("region", { name: "节点占用" })).toBeTruthy();
});
