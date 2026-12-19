import { Card } from "antd";
import { type ReactNode, useId, useState } from "react";
import { SubmitTaskForm } from "./features/tasks/SubmitTaskForm";
import { TaskTable } from "./features/tasks/TaskTable";
import type { ApiClient } from "./api/client";
import { QueryTime } from "./components/QueryNotice";
import { NodeOccupancy } from "./features/cluster/NodeOccupancy";
import { useCluster } from "./features/cluster/useCluster";
import { statusLabels } from "./features/tasks/display";
import { SystemSettings } from "./features/system/SystemSettings";
import { SystemStatus } from "./features/system/SystemStatus";
import { TaskDetailDrawer } from "./features/tasks/TaskDetailDrawer";
import { useTaskDetail } from "./features/tasks/useTaskDetail";
import { useTasks } from "./features/tasks/useTasks";

export function Console({ api }: { api: ApiClient }) {
  const { tasks, refreshTasks, view, setView } = useTasks(api);
  const { cluster, refreshCluster } = useCluster(api);
  // 有详情时保留 ID 供退出动画显示。首次加载失败后关闭则结束本次查询。
  const [detailTarget, setDetailTarget] = useState<{
    id: string;
    open: boolean;
  }>();
  const openId = detailTarget?.open ? detailTarget.id : null;
  const { detail, refreshDetail } = useTaskDetail(
    api,
    detailTarget?.id ?? null,
    openId !== null,
  );
  const [hoveredId, setHoveredId] = useState<string | null>(null);
  const linked = new Set([openId, hoveredId].filter((id) => id !== null));
  function openTask(id: string) {
    setDetailTarget({ id, open: true });
  }
  // 写操作可能改变任何任务，所以打开着的详情总是一起刷新，即使操作的是另一项任务。
  function refreshAfterWrite() {
    void refreshTasks();
    void refreshCluster();
    void refreshDetail();
  }
  const counts = tasks.data?.statusCounts;
  const resources = cluster.data;
  const overview = [
    ["总容量", resources?.totalCapacity, cluster.isRefetchError],
    ["全局空闲", resources?.totalFree, cluster.isRefetchError],
    ["单节点最多空闲", resources?.maxNodeFree, cluster.isRefetchError],
    [statusLabels.RUNNING, counts?.RUNNING, tasks.isRefetchError],
    [statusLabels.QUEUED, counts?.QUEUED, tasks.isRefetchError],
  ] as const;
  return (
    <div className={openId ? "page detail-open" : "page"}>
      <header className="top-bar">
        <div className="top-bar-inner">
          <h1 className="brand">
            <img src="/platform.svg" alt="" width="28" height="28" />
            Mini AI Computing Platform
          </h1>
          <SystemStatus api={api} />
          <SystemSettings api={api} />
        </div>
      </header>
      <main className="console">
        <section className="overview" aria-label="概览">
          <dl>
            {overview.map(([label, value, stale]) => (
              <div key={label}>
                <dt>{label}</dt>
                <dd className={stale ? "stale-data" : undefined}>
                  {value ?? "—"}
                </dd>
              </div>
            ))}
          </dl>
        </section>
        <NodeOccupancy query={cluster} linked={linked} onOpenTask={openTask} />
        <Panel title="提交任务">
          <SubmitTaskForm
            api={api}
            refresh={refreshAfterWrite}
            onOpenTask={openTask}
          />
        </Panel>
        <Panel title="任务" extra={<QueryTime query={tasks} />}>
          <TaskTable
            query={tasks}
            view={view}
            onViewChange={setView}
            api={api}
            refresh={refreshAfterWrite}
            openId={openId}
            onOpenTask={openTask}
            onHover={setHoveredId}
          />
        </Panel>
      </main>
      <TaskDetailDrawer
        query={detail}
        open={openId !== null}
        onClose={() =>
          setDetailTarget((t) =>
            t && detail.data ? { ...t, open: false } : undefined,
          )
        }
      />
    </div>
  );
}

function Panel({
  title,
  extra,
  children,
}: {
  title: string;
  extra?: ReactNode;
  children: ReactNode;
}) {
  const id = useId();
  return (
    <section aria-labelledby={id}>
      <Card title={<h2 id={id}>{title}</h2>} extra={extra}>
        {children}
      </Card>
    </section>
  );
}
