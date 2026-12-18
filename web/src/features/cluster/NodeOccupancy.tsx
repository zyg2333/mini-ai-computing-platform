import type { UseQueryResult } from "@tanstack/react-query";
import { Skeleton } from "antd";
import { type CSSProperties, useEffect, useId, useState } from "react";
import type { components } from "../../api/schema";
import { QueryNotice } from "../../components/QueryNotice";

type Cluster = components["schemas"]["Cluster"];
type ClusterNode = components["schemas"]["Node"];
type Slot = components["schemas"]["Slot"];

/** 节点卡片直接构成这个区块，不再包进外层卡片。 */
export function NodeOccupancy({ query }: { query: UseQueryResult<Cluster> }) {
  const id = useId();
  return (
    <section className="node-occupancy" aria-labelledby={id}>
      <h2 id={id}>节点占用</h2>
      <QueryNotice query={query} />
      {query.isPending && <Skeleton active title={false} />}
      {query.data && (
        <div className={`nodes${query.isRefetchError ? " stale-data" : ""}`}>
          {query.data.nodes.map((node) => (
            <NodeCard key={node.name} node={node} />
          ))}
        </div>
      )}
    </section>
  );
}

function NodeCard({ node }: { node: ClusterNode }) {
  const id = useId();
  return (
    <article className="node" aria-labelledby={id}>
      <h3 id={id}>
        <strong>{node.name}</strong>
        {` · 容量 ${node.capacity} · 空闲 ${node.free}`}
      </h3>
      <ol className="slots">
        {node.slots.map((slot) => (
          <SlotCell key={slot.index} slot={slot} />
        ))}
      </ol>
    </article>
  );
}

const highlightMs = 3000;

// 槽位底色由任务 ID 决定，刷新后不变，只辅助区分，归属以文字为准。
// 避开红色和绿色，以免误读为错误或成功。
const taskHues = [250, 190, 40, 295, 75, 330];

function SlotCell({ slot }: { slot: Slot }) {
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
    return (
      <li
        className={classes.join(" ")}
        title={`槽位 ${slot.index}`}
        aria-label={`槽位 ${slot.index}：空闲`}
      />
    );
  }
  classes.push("slot-taken");
  const shortId = slot.taskId.slice(0, 8);
  const hue = taskHues[parseInt(shortId, 16) % taskHues.length];
  return (
    <li
      className={classes.join(" ")}
      style={{ "--task-hue": hue } as CSSProperties}
      title={`槽位 ${slot.index} · ${slot.taskName} · ${shortId}`}
      aria-label={`槽位 ${slot.index}：${slot.taskName} · ${shortId}`}
    >
      <span className="slot-task">{slot.taskName}</span>
      <span className="slot-id"> · {shortId}</span>
    </li>
  );
}
