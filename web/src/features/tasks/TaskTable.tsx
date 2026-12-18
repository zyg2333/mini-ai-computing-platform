import type { UseQueryResult } from "@tanstack/react-query";
import { Table, Tag, type TableColumnsType } from "antd";
import { QueryNotice } from "../../components/QueryNotice";
import type { components } from "../../api/schema";
import { type Task, taskLocation, waitDuration } from "./display";

const colors = {
  RUNNING: "success",
  QUEUED: "processing",
  COMPLETED: "default",
  CANCELED: "default",
};

const columns: TableColumnsType<Task> = [
  {
    title: "任务",
    key: "task",
    className: "task-name",
    render: (_, task) => `${task.name} · ${task.id.slice(0, 8)}`,
  },
  { title: "GPU", dataIndex: "requestedGpus", width: 68, align: "right" },
  {
    title: "状态",
    key: "status",
    width: 130,
    render: (_, task) => <Tag color={colors[task.status]}>{task.status}</Tag>,
  },
  {
    title: "位置或排队原因",
    key: "location",
    render: (_, task) => taskLocation(task),
  },
  {
    title: "等待",
    key: "wait",
    width: 110,
    render: (_, task) => waitDuration(task.waitSeconds),
  },
  {
    title: "提交时间",
    key: "submittedAt",
    width: 190,
    render: (_, task) => (
      <time dateTime={task.submittedAt}>
        {new Date(task.submittedAt).toLocaleString()}
      </time>
    ),
  },
  { title: "操作", key: "actions", width: 76 },
];

type TaskList = components["schemas"]["TaskList"];

export function TaskTable({ query }: { query: UseQueryResult<TaskList> }) {
  return (
    <>
      <QueryNotice query={query} />
      {!query.isLoadingError && (
        <Table<Task>
          className={query.isRefetchError ? "stale-data" : undefined}
          rowKey="id"
          tableLayout="fixed"
          dataSource={query.data?.items}
          loading={query.isPending}
          columns={columns}
          pagination={false}
          scroll={{ x: 940 }}
          size="middle"
        />
      )}
    </>
  );
}
