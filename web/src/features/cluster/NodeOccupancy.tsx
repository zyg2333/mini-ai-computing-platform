import type { UseQueryResult } from "@tanstack/react-query";
import { Skeleton } from "antd";
import { type CSSProperties, useEffect, useId, useState } from "react";
import type { components } from "../../api/schema";
import { QueryNotice } from "../../components/QueryNotice";

type Cluster = components["schemas"]["Cluster"];
type Node = components["schemas"]["Node"];
type Slot = components["schemas"]["Slot"];

export function NodeOccupancy({ query }: { query: UseQueryResult<Cluster> }) {
  return (
    <>
      <QueryNotice query={query} />
      {query.isPending && <Skeleton active title={false} />}
      {query.data && (
        <div className={`nodes${query.isRefetchError ? " stale-data" : ""}`}>
          {query.data.nodes.map((node) => (
            <NodeCard key={node.name} node={node} />
          ))}
        </div>
      )}
    </>
  );
}

function NodeCard({ node }: { node: Node }) {
  const id = useId();
  // 卡片宽度按容量分配，各节点的槽位大小一致。
  const style = { "--capacity": node.capacity } as CSSProperties;
  return (
    <article className="node" aria-labelledby={id} style={style}>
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

// 同一任务的槽位用同一种颜色，相邻任务一眼可分。
const taskHues = [250, 160, 30, 200, 330, 100, 280, 10];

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
    return <li className={classes.join(" ")} title={`槽位 ${slot.index}`} />;
  }
  classes.push("slot-taken");
  const shortId = slot.taskId.slice(0, 8);
  const hue = taskHues[parseInt(shortId, 16) % taskHues.length];
  return (
    <li
      className={classes.join(" ")}
      style={{ "--task-hue": hue } as CSSProperties}
      title={`槽位 ${slot.index} · ${slot.taskName} · ${shortId}`}
    >
      <span className="slot-task">{slot.taskName}</span>
      <span className="slot-id"> · {shortId}</span>
    </li>
  );
}
