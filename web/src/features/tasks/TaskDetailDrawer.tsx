import { TaskStatusTag } from "./TaskStatusTag";
import { Drawer, Skeleton, Typography } from "antd";
import type { TaskResponse, TaskExecution } from "../../api/client";
import { useId } from "react";
import {
  BlockTitle,
  QueryNotice,
  QueryTime,
} from "../../components/QueryNotice";
import type { FreshQuery } from "../../lib/useFreshQuery";
import { useMediaQuery } from "../../lib/useMediaQuery";
import {
  localTime,
  requestedGpusText,
  slotsText,
  taskLocation,
  waitDuration,
} from "./display";

type TaskDetail = TaskResponse<"TaskDetail">;
type TaskEvent = TaskResponse<"TaskEvent">;

const eventLabels: Record<TaskEvent["kind"], string> = {
  SUBMITTED: "提交",
  ADMITTED: "放行",
  JOB_CREATED: "Job 已创建",
  POD_STARTED: "Pod 开始运行",
  CANCEL_REQUESTED: "取消请求",
  COMPLETED: "完成",
  FAILED: "失败",
  CANCELED: "取消",
};

function eventText(event: TaskEvent) {
  switch (event.kind) {
    case "SUBMITTED":
      return `${event.details.name}，${requestedGpusText(event.details.requestedGpus, "event")}`;
    case "ADMITTED":
      return "round" in event.details
        ? `第 ${event.details.round} 轮，取得 ${event.details.gpus} 个 GPU 额度`
        : slotsText(event.details);
    case "JOB_CREATED":
      return `UID ${event.details.jobUid}`;
    case "POD_STARTED":
      return `节点 ${event.details.nodeName}`;
    case "CANCEL_REQUESTED":
      return "清理集群对象后归还额度";
    default: {
      const { released } = event.details;
      if (!released) return "未占用资源";
      return "round" in released
        ? `第 ${released.round} 轮，归还 ${released.gpus} 个 GPU 额度`
        : `归还 ${slotsText(released)}`;
    }
  }
}

function ExecutionInfo({ execution }: { execution: TaskExecution }) {
  return (
    <section className="execution-info" aria-labelledby="execution-heading">
      <h3 id="execution-heading">执行信息</h3>
      <dl>
        <dt>Job 名称</dt>
        <dd>{execution.jobName ?? "—"}</dd>
        <dt>Job UID</dt>
        <dd>{execution.jobUid ?? "—"}</dd>
        <dt>Pod 阶段</dt>
        <dd>{execution.podPhase ?? "—"}</dd>
        <dt>所在节点</dt>
        <dd>{execution.podNode ?? "—"}</dd>
        <dt>最近观测</dt>
        <dd>
          {execution.observedAt ? (
            <time dateTime={execution.observedAt}>
              {localTime(execution.observedAt)}
            </time>
          ) : (
            "—"
          )}
        </dd>
        {execution.failureReason !== null && (
          <>
            <dt>失败原因</dt>
            <dd>{execution.failureReason || "—"}</dd>
          </>
        )}
      </dl>
    </section>
  );
}

/**
 * 只用于查看。不加遮罩，也不锁定焦点：抽屉打开时仍可在表格中操作任务，
 * 背后的节点占用保持可见。窄窗口放不下右侧抽屉和页面，改为从底部打开的
 * 半屏面板。断点与 global.css 中 `.page.detail-open` 的相同。
 */
export function TaskDetailDrawer({
  kubernetes,
  query,
  open,
  onClose,
}: {
  kubernetes: boolean;
  query: FreshQuery<TaskDetail>;
  open: boolean;
  onClose: () => void;
}) {
  const task = query.data;
  const stale = !!task && query.isRefetchError;
  const nameId = useId();
  const wide = useMediaQuery("(min-width: 48rem)");
  return (
    <Drawer
      open={open}
      onClose={onClose}
      mask={false}
      aria-modal={false}
      placement={wide ? "right" : "bottom"}
      size={wide ? "var(--detail-width)" : "var(--detail-height)"}
      rootClassName={stale ? "task-detail stale" : "task-detail"}
      title={
        task && (
          <BlockTitle stale={stale}>
            <span id={nameId} className="task-name">
              {task.name}
            </span>
          </BlockTitle>
        )
      }
      extra={<QueryTime query={query} />}
      // 对话框的名称只取任务名，不含标题旁的“已过时”。
      aria-labelledby={task ? nameId : undefined}
      aria-label={task ? undefined : "任务详情"}
    >
      <QueryNotice query={query} />
      {query.isPending && open && <Skeleton active />}
      {task && (
        <>
          <Typography.Text className="task-id" copyable>
            {task.id}
          </Typography.Text>
          <div className="task-state">
            <TaskStatusTag status={task.status} kubernetes={kubernetes} />
            {(task.status === "RUNNING" || task.queueReason) && (
              <span>{taskLocation(task)}</span>
            )}
          </div>
          <div className="task-facts">
            <span>{requestedGpusText(task.requestedGpus, "detail")}</span>
            <span>等待 {waitDuration(task.waitSeconds)}</span>
          </div>
          {kubernetes && task.execution && (
            <ExecutionInfo execution={task.execution} />
          )}
          <ol className="timeline">
            {task.events.map((event, index) => (
              <li key={index} data-kind={event.kind}>
                <strong>{eventLabels[event.kind]}</strong>
                <time dateTime={event.occurredAt}>
                  {localTime(event.occurredAt)}
                </time>
                <p>{eventText(event)}</p>
              </li>
            ))}
          </ol>
        </>
      )}
    </Drawer>
  );
}
