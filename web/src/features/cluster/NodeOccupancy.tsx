import { Skeleton } from "antd";
import { type CSSProperties, useEffect, useId, useState } from "react";
import type { components } from "../../api/schema";
import {
  QueryNotice,
  QueryTime,
  StaleMark,
} from "../../components/QueryNotice";
import type { FreshQuery } from "../../lib/useFreshQuery";
import { type Cluster, isQuotaCluster } from "./useCluster";

type ClusterNode = components["schemas"]["Node"];
type Slot = components["schemas"]["Slot"];

type SlotLinks = {
  /** 悬停在任务行上或在详情中打开的任务，它们的槽位加深底色并加内描边。 */
  linked: ReadonlySet<string>;
  onOpenTask: (id: string) => void;
};

/** 节点卡片直接构成这个区块，不再包进外层卡片。 */
export function NodeOccupancy({
  query,
  ...links
}: { query: FreshQuery<Cluster> } & SlotLinks) {
  const id = useId();
  const data = query.data && !isQuotaCluster(query.data) ? query.data : null;
  const stale = data !== null && query.isRefetchError;
  return (
    <section
      className={stale ? "node-occupancy stale" : "node-occupancy"}
      aria-labelledby={id}
    >
      <div className="occupancy-heading">
        <div className="block-title">
          <h2 id={id}>节点占用</h2>
          {stale && <StaleMark />}
        </div>
        <QueryTime query={query} />
      </div>
      <QueryNotice query={query} />
      {query.isPending && <Skeleton active title={false} />}
      {data && (
        <div className="nodes">
          {data.nodes.map((node) => (
            <NodeCard key={node.name} node={node} {...links} />
          ))}
        </div>
      )}
    </section>
  );
}

function NodeCard({ node, ...links }: { node: ClusterNode } & SlotLinks) {
  const id = useId();
  return (
    <article className="node" aria-labelledby={id}>
      <h3 id={id}>
        <strong>{node.name}</strong>
        {` · 容量 ${node.capacity} · 空闲 ${node.free}`}
      </h3>
      <ol className="slots">
        {node.slots.map((slot) => (
          <SlotCell key={slot.index} slot={slot} {...links} />
        ))}
      </ol>
    </article>
  );
}

const highlightMs = 3000;

// 槽位底色由任务 ID 决定，刷新后不变，只辅助区分，归属以文字为准。
// 避开红色和绿色，以免误读为错误或成功。
const taskHues = [250, 190, 40, 295, 75, 330];

function SlotCell({ slot, linked, onOpenTask }: { slot: Slot } & SlotLinks) {
  // 槽位首次渲染时的归属来自首次加载，不算变化。
  const [owner, setOwner] = useState(slot.taskId);
  const [changes, setChanges] = useState(0);
  const [settled, setSettled] = useState(0);
  if (slot.taskId !== owner) {
    setOwner(slot.taskId);
    setChanges(changes + 1);
  }
  useEffect(() => {
    if (changes === 0) return;
    const timer = setTimeout(() => setSettled(changes), highlightMs);
    return () => clearTimeout(timer);
  }, [changes]);

  const classes = ["slot"];
  if (changes > settled) classes.push("slot-changed");
  if (!slot.taskId) {
    classes.push("slot-free");
    return (
      <li
        className={classes.join(" ")}
        title={`槽位 ${slot.index}`}
        aria-label={`槽位 ${slot.index}：空闲`}
      >
        空闲
      </li>
    );
  }
  classes.push("slot-taken");
  const taskId = slot.taskId;
  if (linked.has(taskId)) classes.push("slot-linked");
  const shortId = taskId.slice(0, 8);
  const hue = taskHues[parseInt(shortId, 16) % taskHues.length];
  return (
    <li
      className={classes.join(" ")}
      style={{ "--task-hue": hue } as CSSProperties}
    >
      <button
        type="button"
        aria-haspopup="dialog"
        title={`槽位 ${slot.index} · ${slot.taskName} · ${shortId}`}
        aria-label={`槽位 ${slot.index}：${slot.taskName} · ${shortId}`}
        onClick={() => onOpenTask(taskId)}
      >
        <span className="slot-task">{slot.taskName}</span>
        <span className="slot-id"> · {shortId}</span>
      </button>
    </li>
  );
}
