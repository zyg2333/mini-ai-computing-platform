import { useMutation, type UseQueryResult } from "@tanstack/react-query";
import {
  Button,
  notification,
  Popconfirm,
  Table,
  Tag,
  type TableColumnsType,
} from "antd";
import { useRef, useState } from "react";
import { QueryNotice } from "../../components/QueryNotice";
import type { ApiClient, TaskOperation } from "../../api/client";
import type { components } from "../../api/schema";
import { type Task, taskLabel, taskLocation, waitDuration } from "./display";
import { changeFeedback } from "./feedback";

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
    render: (_, task) => taskLabel(task),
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
];

type TaskList = components["schemas"]["TaskList"];
type TaskAction = { task: Task; operation: TaskOperation };

export function TaskTable({
  query,
  api,
  refresh,
}: {
  query: UseQueryResult<TaskList>;
  api: ApiClient;
  refresh: () => void;
}) {
  const [notice, holder] = notification.useNotification();
  const inFlight = useRef(new Set<string>());
  const [pending, setPending] = useState<string[]>([]);
  const change = useMutation({
    mutationFn: ({ task, operation }: TaskAction) =>
      api.changeTask({ id: task.id, operation }),
    retry: false,
    networkMode: "always",
    onSettled: (result, error, { task, operation }) => {
      const id = task.id;
      inFlight.current.delete(id);
      setPending([...inFlight.current]);
      refresh();
      const feedback = changeFeedback(result, error);
      if (feedback.type === "warning") {
        notice.open({
          key: id,
          ...feedback,
          description: `${operation === "complete" ? "完成" : "取消"} ${taskLabel(task)}`,
          duration: 0,
          actions: (
            <Button
              size="small"
              autoInsertSpace={false}
              onClick={() => run(task, operation)}
            >
              重试
            </Button>
          ),
        });
      } else {
        notice.open({ key: id, ...feedback });
      }
    },
  });
  function run(task: Task, operation: TaskOperation) {
    const id = task.id;
    if (inFlight.current.has(id)) return;
    inFlight.current.add(id);
    setPending([...inFlight.current]);
    notice.destroy(id);
    change.mutate({ task, operation });
  }
  const actions: TableColumnsType<Task>[number] = {
    title: "操作",
    key: "actions",
    width: 128,
    render: (_, task) => {
      if (task.status !== "RUNNING" && task.status !== "QUEUED") return null;
      const disabled = pending.includes(task.id);
      return (
        <>
          {task.status === "RUNNING" && (
            <Button
              size="small"
              type="link"
              autoInsertSpace={false}
              disabled={disabled}
              onClick={() => run(task, "complete")}
            >
              完成
            </Button>
          )}
          <Popconfirm
            disabled={disabled}
            destroyOnHidden
            title="确定要取消任务吗？"
            description={taskLabel(task)}
            okText="确认取消"
            okButtonProps={{ danger: true, disabled }}
            cancelText="保留任务"
            onConfirm={() => run(task, "cancel")}
          >
            <Button
              size="small"
              type="link"
              danger
              autoInsertSpace={false}
              disabled={disabled}
            >
              取消
            </Button>
          </Popconfirm>
        </>
      );
    },
  };
  return (
    <>
      {holder}
      <QueryNotice query={query} />
      {!query.isLoadingError && (
        <Table<Task>
          className={query.isRefetchError ? "stale-data" : undefined}
          rowKey="id"
          tableLayout="fixed"
          dataSource={query.data?.items}
          loading={query.isPending}
          columns={[...columns, actions]}
          pagination={false}
          scroll={{ x: 940 }}
          size="middle"
        />
      )}
    </>
  );
}
