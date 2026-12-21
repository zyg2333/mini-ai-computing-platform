import type { TaskResponse } from "../../api/client";
import type { components } from "../../api/schema";

export type Task = TaskResponse<"Task">;
type Placement = components["schemas"]["Placement"];

export const statusLabels: Record<Task["status"], string> = {
  QUEUED: "排队",
  RUNNING: "运行",
  CANCELING: "取消中",
  FAILED: "失败",
  COMPLETED: "已完成",
  CANCELED: "已取消",
};

export const quotaStatusLabels = { ...statusLabels, RUNNING: "已放行" };

// 文字对底色至少 4.5:1（WCAG 2.2 AA）。沿用排队蓝、运行绿、取消中琥珀、失败红，
// 两种终态都用中性色，靠深浅区分。
export const statusColors: Record<
  Task["status"],
  { color: string; background: string }
> = {
  QUEUED: { color: "#0b4fb3", background: "#e6f4ff" },
  RUNNING: { color: "#237804", background: "#f6ffed" },
  CANCELING: { color: "#874d00", background: "#fff7e6" },
  FAILED: { color: "#b42318", background: "#fff1f0" },
  COMPLETED: { color: "#171932", background: "#f0f1f6" },
  CANCELED: { color: "#515772", background: "#f5f5f5" },
};

// 系统信息和资源视图都还不可用时，任务契约也能表明已采用额度。
export function isQuotaTask(task: Task) {
  return task.execution !== null;
}

export function taskLabel(task: Task) {
  return `${task.name} · ${task.id.slice(0, 8)}`;
}

export function requestedGpusText(
  count: Task["requestedGpus"],
  context: "table" | "detail" | "event",
) {
  if (count === null) return "申请量超出浏览器精确显示范围";
  if (context === "event") return `申请 ${count} 个 GPU`;
  if (context === "detail") return `${count} GPU`;
  return String(count);
}

export function slotsText({ nodeName, slots }: Placement) {
  const range =
    slots.length > 1 && slots.at(-1) === slots[0] + slots.length - 1;
  const numbers = range ? `${slots[0]}–${slots.at(-1)}` : slots.join("、");
  return `${nodeName} 槽位 ${numbers}`;
}

export function taskLocation({
  status,
  execution,
  placement,
  queueReason,
}: Task) {
  if (status === "RUNNING" && execution) {
    if (!execution.jobUid) return "Job 尚未确认";
    if (!execution.podPhase) return "等待 Pod";
    const phase = execution.podPhase;
    return phase === "Succeeded" || phase === "Failed" ? phase : `Pod ${phase}`;
  }
  if (placement) return slotsText(placement);
  if (!queueReason) return "—";
  const { kind, totalFree, maxNodeFree, maxNodeAllocatable } = queueReason;
  switch (kind) {
    case "INSUFFICIENT_TOTAL":
      if (maxNodeAllocatable !== undefined) {
        return `总量不足，剩余额度 ${totalFree} 个 GPU，最大单节点可分配量 ${maxNodeAllocatable} 个 GPU`;
      }
      return `总量不足，全局空闲 ${totalFree} 个`;
    case "FRAGMENTED":
      return `资源碎片，全局空闲 ${totalFree} 个，单节点最多空闲 ${maxNodeFree} 个`;
    case "BLOCKED_BY_HEAD":
      return "被队头阻塞";
  }
}

export function waitDuration(seconds: number) {
  const hours = Math.floor(seconds / 3600);
  const minutes = Math.floor(seconds / 60) % 60;
  const prefix = hours ? `${hours}时` : "";
  const middle = hours || minutes ? `${minutes}分` : "";
  return `${prefix}${middle}${seconds % 60}秒`;
}

export function localTime(iso: string) {
  return new Date(iso).toLocaleString();
}
