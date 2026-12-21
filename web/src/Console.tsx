import { Card } from "antd";
import { type ReactNode, useId, useState } from "react";
import { SubmitTaskForm } from "./features/tasks/SubmitTaskForm";
import { TaskTable } from "./features/tasks/TaskTable";
import type { ApiClient } from "./api/client";
import { QueryTime, StaleMark } from "./components/QueryNotice";
import { NodeOccupancy } from "./features/cluster/NodeOccupancy";
import { NodeQuota } from "./features/cluster/NodeQuota";
import { isQuotaCluster, useCluster } from "./features/cluster/useCluster";
import { isQuotaTask, statusLabels } from "./features/tasks/display";
import { SystemSettings } from "./features/system/SystemSettings";
import { SystemStatus } from "./features/system/SystemStatus";
import { useSystem } from "./features/system/useSystem";
import { TaskDetailDrawer } from "./features/tasks/TaskDetailDrawer";
import { useTaskDetail } from "./features/tasks/useTaskDetail";
import { useTasks } from "./features/tasks/useTasks";

export function Console({ api }: { api: ApiClient }) {
  const { tasks, refreshTasks, view, setView } = useTasks(api);
  const { cluster, refreshCluster } = useCluster(api);
  const system = useSystem(api);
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
  // 执行模式以系统信息为准，系统信息到达前才按资源或任务数据的形态选择。
  // 形态与模式不符的旧数据不显示，等待下一轮轮询。
  // 只靠任务识别出额度模式后，切换到空的筛选页也保留该判断。
  const [quotaSeen, setQuotaSeen] = useState(false);
  if (
    !quotaSeen &&
    !system.data &&
    !resources &&
    (tasks.data?.items.some(isQuotaTask) ||
      (detail.data && isQuotaTask(detail.data)))
  ) {
    setQuotaSeen(true);
  }
  const kubernetes = system.data
    ? system.data.mode === "k8s"
    : resources
      ? isQuotaCluster(resources)
      : quotaSeen;
  const quota = resources && isQuotaCluster(resources) ? resources : undefined;
  const slots = resources && !isQuotaCluster(resources) ? resources : undefined;
  const resourceSummary: [string, number | undefined][] = kubernetes
    ? [
        ["可分配总量", quota?.totalAllocatable],
        ["已放行额度", quota?.admitted],
        ["剩余额度", quota?.remaining],
        ["最大单节点可分配", quota?.maxNodeAllocatable],
      ]
    : [
        ["总容量", slots?.totalCapacity],
        ["全局空闲", slots?.totalFree],
        ["单节点最多空闲", slots?.maxNodeFree],
      ];
  const overview = [
    ...resourceSummary.map(
      ([label, value]) => [label, value, cluster.isRefetchError] as const,
    ),
    [
      kubernetes ? "已放行任务" : statusLabels.RUNNING,
      counts?.RUNNING,
      tasks.isRefetchError,
    ] as const,
    [statusLabels.QUEUED, counts?.QUEUED, tasks.isRefetchError] as const,
  ];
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
          <dl className={kubernetes ? "quota-overview" : undefined}>
            {overview.map(([label, value, refetchError]) => {
              // 只有仍在显示旧数值的项标为过时，占位符不标。
              const stale = refetchError && value !== undefined;
              return (
                <div key={label} className={stale ? "stale" : undefined}>
                  <dt>
                    {label}
                    {stale && <StaleMark />}
                  </dt>
                  <dd>{value ?? "—"}</dd>
                </div>
              );
            })}
          </dl>
        </section>
        {kubernetes ? (
          <NodeQuota query={cluster} />
        ) : (
          <NodeOccupancy
            query={cluster}
            linked={linked}
            onOpenTask={openTask}
          />
        )}
        <Panel title="提交任务">
          <SubmitTaskForm
            api={api}
            refresh={refreshAfterWrite}
            onOpenTask={openTask}
          />
        </Panel>
        <Panel
          title="任务"
          stale={tasks.isRefetchError}
          extra={<QueryTime query={tasks} />}
        >
          <TaskTable
            kubernetes={kubernetes}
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
        kubernetes={kubernetes}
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
  stale = false,
  extra,
  children,
}: {
  title: string;
  /** 刷新失败、仍在显示旧数据。 */
  stale?: boolean;
  extra?: ReactNode;
  children: ReactNode;
}) {
  const id = useId();
  return (
    <section aria-labelledby={id}>
      <Card
        className={stale ? "stale" : undefined}
        title={
          <div className="block-title">
            <h2 id={id}>{title}</h2>
            {stale && <StaleMark />}
          </div>
        }
        extra={extra}
      >
        {children}
      </Card>
    </section>
  );
}
