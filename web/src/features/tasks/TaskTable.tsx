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
import {
  localTime,
  statusColors,
  type Task,
  taskLabel,
  taskLocation,
  waitDuration,
} from "./display";
import { changeFeedback, type TaskAction } from "./feedback";

const columns: TableColumnsType<Task> = [
  {
    title: "任务",
    key: "task",
    className: "task-name",
    // 点击由行处理。按钮让键盘也能打开详情。
    render: (_, task) => (
      <button type="button" className="task-open" aria-haspopup="dialog">
        {taskLabel(task)}
      </button>
    ),
  },
  { title: "GPU", dataIndex: "requestedGpus", width: 68, align: "right" },
  {
    title: "状态",
    key: "status",
    width: 130,
    render: (_, task) => (
      <Tag color={statusColors[task.status]}>{task.status}</Tag>
    ),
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
      <time dateTime={task.submittedAt}>{localTime(task.submittedAt)}</time>
    ),
  },
];

type TaskList = components["schemas"]["TaskList"];

function isActive(task: Task) {
  return task.status === "RUNNING" || task.status === "QUEUED";
}

function useTaskActions(api: ApiClient, refresh: () => void) {
  const [notice, holder] = notification.useNotification();
  // 按任务同步拦截连击，按钮在下一次渲染时读取快照。
  const inFlight = useRef(new Set<string>());
  const [pending, setPending] = useState<string[]>([]);
  function markPending(id: string, active: boolean) {
    if (active) inFlight.current.add(id);
    else inFlight.current.delete(id);
    setPending([...inFlight.current]);
  }

  const change = useMutation({
    mutationFn: ({ task, operation }: TaskAction) =>
      api.changeTask({ id: task.id, operation }),
    retry: false,
    networkMode: "always",
    onSettled: (result, error, action) => {
      const id = action.task.id;
      markPending(id, false);
      refresh();
      const { canRetry, ...feedback } = changeFeedback(action, result, error);
      notice.open({
        key: id,
        ...feedback,
        actions: canRetry && (
          <Button
            size="small"
            autoInsertSpace={false}
            onClick={() => run(action.task, action.operation)}
          >
            重试
          </Button>
        ),
      });
    },
  });
  function run(task: Task, operation: TaskOperation) {
    const id = task.id;
    if (inFlight.current.has(id)) return;
    markPending(id, true);
    notice.destroy(id);
    change.mutate({ task, operation });
  }
  return { run, pending, holder };
}

export function TaskTable({
  query,
  api,
  refresh,
  openId,
  onOpenTask,
  onHover,
}: {
  query: UseQueryResult<TaskList>;
  api: ApiClient;
  refresh: () => void;
  /** 详情抽屉中打开的任务。 */
  openId: string | null;
  onOpenTask: (id: string) => void;
  onHover: (id: string | null) => void;
}) {
  const { run, pending, holder } = useTaskActions(api, refresh);
  const actions: TableColumnsType<Task>[number] = {
    title: "操作",
    key: "actions",
    width: 128,
    // 点击操作不打开详情。确认框渲染在 body 中，但 React 事件沿组件树冒泡，
    // 同样会经过这个单元格。终态行没有操作，点击空白处仍打开详情。
    onCell: (task) =>
      isActive(task) ? { onClick: (event) => event.stopPropagation() } : {},
    render: (_, task) => {
      if (!isActive(task)) return null;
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
          rowClassName={(task) =>
            task.id === openId ? "task-row task-row-open" : "task-row"
          }
          onRow={(task) => ({
            onClick: () => onOpenTask(task.id),
            onMouseEnter: () => onHover(task.id),
            onMouseLeave: () => onHover(null),
          })}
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
