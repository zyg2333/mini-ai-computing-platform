import { Card, Empty } from "antd";
import { useQuery, useQueryClient } from "@tanstack/react-query";
import { type ReactNode, useId } from "react";
import { SubmitTaskForm } from "./features/tasks/SubmitTaskForm";
import { TaskTable } from "./features/tasks/TaskTable";
import type { ApiClient } from "./api/client";
import { SystemSettings } from "./features/system/SystemSettings";
import { SystemStatus } from "./features/system/SystemStatus";

const taskListKey = ["tasks"];

export function Console({ api }: { api: ApiClient }) {
  const queryClient = useQueryClient();
  const tasks = useQuery({
    queryKey: taskListKey,
    queryFn: ({ signal }) => api.listTasks(signal),
    networkMode: "always",
    retry: false,
  });
  async function refreshTasks() {
    // 首次查询还没有缓存时，直接 refetch 会复用提交前的请求。
    await queryClient.cancelQueries({ queryKey: taskListKey });
    await tasks.refetch();
  }

  const counts = tasks.data?.statusCounts;
  const overview = [
    ["总容量", null],
    ["全局空闲", null],
    ["单节点最多空闲", null],
    ["运行", counts?.RUNNING],
    ["排队", counts?.QUEUED],
  ] as const;
  return (
    <>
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
            {overview.map(([label, value]) => (
              <div key={label}>
                <dt>{label}</dt>
                <dd>{value ?? "—"}</dd>
              </div>
            ))}
          </dl>
        </section>
        <Panel title="节点占用">
          <Empty image={Empty.PRESENTED_IMAGE_SIMPLE} description={false} />
        </Panel>
        <Panel title="提交任务">
          <SubmitTaskForm api={api} refresh={refreshTasks} />
        </Panel>
        <Panel title="任务">
          {tasks.isError && <p>加载失败</p>}
          <TaskTable tasks={tasks.data?.items} loading={tasks.isPending} />
        </Panel>
      </main>
    </>
  );
}

function Panel({ title, children }: { title: string; children: ReactNode }) {
  const id = useId();
  return (
    <section aria-labelledby={id}>
      <Card title={<h2 id={id}>{title}</h2>}>{children}</Card>
    </section>
  );
}
