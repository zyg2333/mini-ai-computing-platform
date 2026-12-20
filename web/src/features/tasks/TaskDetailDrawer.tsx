import { Drawer, Skeleton, Tag, Typography } from "antd";
import type { components } from "../../api/schema";
import { QueryNotice, QueryTime } from "../../components/QueryNotice";
import type { FreshQuery } from "../../lib/useFreshQuery";
import { useMediaQuery } from "../../lib/useMediaQuery";
import {
  localTime,
  slotsText,
  quotaStatusLabels,
  statusColors,
  taskLocation,
  waitDuration,
} from "./display";

type TaskDetail = components["schemas"]["TaskDetail"];
type TaskEvent = components["schemas"]["TaskEvent"];

const eventLabels: Record<TaskEvent["kind"], string> = {
  SUBMITTED: "提交",
  ADMITTED: "放行",
  COMPLETED: "完成",
  CANCELED: "取消",
};

function eventText(event: TaskEvent) {
  switch (event.kind) {
    case "SUBMITTED":
      return `${event.details.name}，申请 ${event.details.requestedGpus} 个 GPU`;
    case "ADMITTED":
      return "round" in event.details
        ? `第 ${event.details.round} 轮，取得 ${event.details.gpus} 个 GPU 额度`
        : slotsText(event.details);
    default: {
      const { released } = event.details;
      return released ? `归还 ${slotsText(released)}` : "未占用资源";
    }
  }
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
  const wide = useMediaQuery("(min-width: 48rem)");
  return (
    <Drawer
      open={open}
      onClose={onClose}
      mask={false}
      aria-modal={false}
      placement={wide ? "right" : "bottom"}
      size={wide ? "var(--detail-width)" : "var(--detail-height)"}
      rootClassName="task-detail"
      title={task && <span className="task-name">{task.name}</span>}
      extra={<QueryTime query={query} />}
      aria-label={task ? undefined : "任务详情"}
    >
      <QueryNotice query={query} />
      {query.isPending && open && <Skeleton active />}
      {task && (
        <div className={query.isRefetchError ? "stale-data" : undefined}>
          <Typography.Text className="task-id" copyable>
            {task.id}
          </Typography.Text>
          <div className="task-state">
            <Tag color={statusColors[task.status]}>
              {kubernetes ? quotaStatusLabels[task.status] : task.status}
            </Tag>
            {(task.status === "RUNNING" || task.queueReason) && (
              <span>{taskLocation(task)}</span>
            )}
          </div>
          <div className="task-facts">
            <span>{task.requestedGpus} GPU</span>
            <span>等待 {waitDuration(task.waitSeconds)}</span>
          </div>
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
        </div>
      )}
    </Drawer>
  );
}
