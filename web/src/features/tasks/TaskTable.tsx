import { TaskStatusTag } from "./TaskStatusTag";
import { useMutation } from "@tanstack/react-query";
import {
  Button,
  notification,
  Popconfirm,
  Table,
  Tooltip,
  type TableColumnsType,
} from "antd";
import { useRef, useState } from "react";
import { QueryNotice } from "../../components/QueryNotice";
import type { ApiClient, TaskOperation } from "../../api/client";
import type { components } from "../../api/schema";
import {
  localTime,
  quotaStatusLabels,
  requestedGpusText,
  statusLabels,
  type Task,
  taskLabel,
  taskLocation,
  waitDuration,
} from "./display";
import { changeFeedback, type TaskAction } from "./feedback";
import type { TaskListView, useTasks } from "./useTasks";

function columns(
  view: TaskListView,
  kubernetes: boolean,
): TableColumnsType<Task> {
  function sortable(key: TaskListView["sort"]) {
    return {
      key,
      sorter: true,
      sortOrder:
        view.sort !== key ? null : view.order === "asc" ? "ascend" : "descend",
    } as const;
  }
  return [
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
    {
      title: "GPU",
      render: (_, task) => requestedGpusText(task.requestedGpus, "table"),
      width: 88,
      align: "right",
      ...sortable("requestedGpus"),
    },
    {
      title: "状态",
      key: "status",
      width: 130,
      render: (_, task) => (
        <TaskStatusTag status={task.status} kubernetes={kubernetes} />
      ),
    },
    {
      title: kubernetes ? "执行进展或排队原因" : "位置或排队原因",
      key: "location",
      render: (_, task) => taskLocation(task),
    },
    {
      title: "等待",
      ...sortable("waitSeconds"),
      width: 110,
      render: (_, task) => waitDuration(task.waitSeconds),
    },
    {
      title: "提交时间",
      ...sortable("submitted"),
      width: 190,
      render: (_, task) => (
        <time dateTime={task.submittedAt}>{localTime(task.submittedAt)}</time>
      ),
    },
  ];
}

type TaskList = components["schemas"]["TaskList"];

const filters = [
  undefined,
  "QUEUED",
  "RUNNING",
  "COMPLETED",
  "CANCELED",
] as const;

const quotaFilters = [...filters, "CANCELING", "FAILED"] as const;

function StatusFilters({
  kubernetes,
  counts,
  stale,
  selected,
  onSelect,
}: {
  kubernetes: boolean;
  counts?: TaskList["statusCounts"];
  stale: boolean;
  selected?: Task["status"];
  onSelect: (status?: Task["status"]) => void;
}) {
  const total =
    counts && Object.values(counts).reduce((sum, count) => sum + count, 0);
  return (
    <div
      className={stale ? "task-filters stale-data" : "task-filters"}
      role="group"
      aria-label="按状态筛选"
    >
      {(kubernetes ? quotaFilters : filters).map((status) => {
        const labels = kubernetes ? quotaStatusLabels : statusLabels;
        const label = status ? labels[status] : "全部";
        const count = status ? counts?.[status] : total;
        return (
          <Button
            key={status ?? "all"}
            type={selected === status ? "primary" : "default"}
            aria-pressed={selected === status}
            onClick={() => onSelect(status)}
          >
            {`${label} ${count ?? "—"}`}
          </Button>
        );
      })}
    </div>
  );
}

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
  kubernetes,
  query,
  view,
  onViewChange,
  api,
  refresh,
  openId,
  onOpenTask,
  onHover,
}: {
  kubernetes: boolean;
  query: ReturnType<typeof useTasks>["tasks"];
  view: TaskListView;
  onViewChange: (changes: Partial<TaskListView>) => void;
  api: ApiClient;
  refresh: () => void;
  /** 详情抽屉中打开的任务。 */
  openId: string | null;
  onOpenTask: (id: string) => void;
  onHover: (id: string | null) => void;
}) {
  const { run, pending, holder } = useTaskActions(api, refresh);
  const completionHint = "Kubernetes 模式下任务由集群结束";
  const actions: TableColumnsType<Task>[number] = {
    title: "操作",
    key: "actions",
    width: 128,
    // 点击操作不打开详情。确认框渲染在 body 中，但 React 事件沿组件树冒泡，
    // 同样会经过这个单元格。模拟模式终态行没有操作，点击空白处仍打开详情。
    onCell: (task) =>
      kubernetes || isActive(task)
        ? { onClick: (event) => event.stopPropagation() }
        : {},
    render: (_, task) => {
      if (!kubernetes && !isActive(task)) return null;
      const canceling = task.status === "CANCELING";
      const disabled = canceling || pending.includes(task.id);
      return (
        <>
          {kubernetes ? (
            <Tooltip title={completionHint}>
              <span tabIndex={0} aria-label={completionHint}>
                <Button
                  size="small"
                  type="link"
                  autoInsertSpace={false}
                  disabled
                  style={{ pointerEvents: "none" }}
                >
                  完成
                </Button>
              </span>
            </Tooltip>
          ) : (
            task.status === "RUNNING" &&
            task.placement && (
              <Button
                size="small"
                type="link"
                autoInsertSpace={false}
                disabled={disabled}
                onClick={() => run(task, "complete")}
              >
                完成
              </Button>
            )
          )}
          {(isActive(task) || canceling) && (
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
                {canceling ? "取消中" : "取消"}
              </Button>
            </Popconfirm>
          )}
        </>
      );
    },
  };
  return (
    <>
      {holder}
      <QueryNotice query={query} />
      <StatusFilters
        kubernetes={kubernetes}
        counts={query.data?.statusCounts}
        stale={query.isRefetchError}
        selected={view.status}
        onSelect={(status) => onViewChange({ status, page: 1 })}
      />
      {(!query.isError || query.data) && (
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
          loading={query.loading}
          columns={[...columns(view, kubernetes), actions]}
          sortDirections={["descend", "ascend", "descend"]}
          onChange={(pagination, _, sorter, { action }) => {
            if (action === "paginate") {
              onViewChange({ page: pagination.current ?? 1 });
              return;
            }
            if (Array.isArray(sorter) || !sorter.order) return;
            onViewChange({
              page: 1,
              sort: sorter.columnKey as TaskListView["sort"],
              order: sorter.order === "ascend" ? "asc" : "desc",
            });
          }}
          pagination={
            query.data
              ? {
                  current: view.page,
                  pageSize: query.data.pageSize,
                  total: query.data.total,
                  showSizeChanger: false,
                  hideOnSinglePage: true,
                }
              : false
          }
          scroll={{ x: 960 }}
          size="middle"
        />
      )}
    </>
  );
}
