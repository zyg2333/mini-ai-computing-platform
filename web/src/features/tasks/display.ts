import type { components } from "../../api/schema";

export type Task = components["schemas"]["Task"];

export function taskLabel(task: Task) {
  return `${task.name} · ${task.id.slice(0, 8)}`;
}

export function taskLocation({ placement, queueReason }: Task) {
  if (placement) {
    const { nodeName, slots } = placement;
    const range =
      slots.length > 1 && slots.at(-1) === slots[0] + slots.length - 1;
    const numbers = range ? `${slots[0]}–${slots.at(-1)}` : slots.join("、");
    return `${nodeName} 槽位 ${numbers}`;
  }
  if (!queueReason) return "—";
  const { kind, totalFree, maxNodeFree } = queueReason;
  switch (kind) {
    case "INSUFFICIENT_TOTAL":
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
