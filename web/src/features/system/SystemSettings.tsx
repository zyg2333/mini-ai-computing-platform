import type { ApiClient } from "../../api/client";
import type { components } from "../../api/schema";
import { useSystem } from "./useSystem";

type Schemas = components["schemas"];

const modeNames: Record<Schemas["ExecutionMode"], string> = {
  sim: "模拟模式",
  k8s: "Kubernetes 模式",
};

const queueNames: Record<Schemas["QueuePolicy"], string> = {
  "runnable-first": "可运行优先",
  "strict-fifo": "严格先来",
};

const placementNames: Record<Schemas["PlacementPolicy"], string> = {
  "best-fit": "Best Fit",
  "first-fit": "First Fit",
};

/** 启动时选定的执行模式和调度策略。连接失败时不显示，以免误把旧设置当成当前设置。 */
export function SystemSettings({ api }: { api: ApiClient }) {
  const { data, status } = useSystem(api);
  if (status !== "success") return null;

  const settings = [
    {
      kind: "执行模式",
      flag: "mode",
      value: data.mode,
      name: modeNames[data.mode],
    },
    {
      kind: "队列规则",
      flag: "queue-policy",
      value: data.queuePolicy,
      name: queueNames[data.queuePolicy],
    },
    // Kubernetes 模式下节点由集群选择，启动时的 --placement 不起作用。
    data.mode === "k8s"
      ? { kind: "放置规则", flag: "placement", name: "由集群选择" }
      : {
          kind: "放置规则",
          flag: "placement",
          value: data.placement,
          name: placementNames[data.placement],
        },
  ];
  return (
    <ul className="system-settings" aria-label="启动设置">
      {settings.map(({ kind, flag, value, name }) => (
        <li
          key={flag}
          title={value ? `${kind} --${flag}=${value}` : `${kind} ${name}`}
        >
          {name}
        </li>
      ))}
    </ul>
  );
}
