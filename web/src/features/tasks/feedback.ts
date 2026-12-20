import type { NotificationArgsProps } from "antd";
import {
  ApiError,
  type TaskOperation,
  type TaskResponse,
  type TaskSubmission,
} from "../../api/client";
import type { components } from "../../api/schema";
import { type Task, taskLabel, taskLocation } from "./display";

export type TaskAction = { task: Task; operation: TaskOperation };

const operationLabels: Record<TaskOperation, string> = {
  complete: "完成",
  cancel: "取消",
};

// 只有明确拒绝请求的错误码才能排除写入。代理也可能返回带 code 的 JSON。
const rejectionCodes = new Set<components["schemas"]["ErrorCode"]>([
  "NOT_FOUND",
  "METHOD_NOT_ALLOWED",
  "INVALID_ARGUMENT",
  "GPU_REQUEST_EXCEEDS_LIMIT",
  "STATE_CONFLICT",
  "COMPLETE_NOT_SUPPORTED",
  "TASK_NOT_FOUND",
]);

export function isWriteRejection(error: Error | null): error is ApiError {
  return (
    error instanceof ApiError &&
    error.code !== undefined &&
    rejectionCodes.has(error.code)
  );
}

type SubmissionFeedback =
  | { field: keyof TaskSubmission; message: string }
  | {
      role: "status" | "alert";
      type: "success" | "info" | "warning" | "error";
      title: string;
    };

export function submissionFeedback(
  task: Task | undefined,
  error: Error | null,
): SubmissionFeedback | undefined {
  if (task) {
    return task.status === "RUNNING"
      ? {
          role: "status",
          type: "success",
          title: task.placement
            ? `已放行 ${task.name} 到 ${taskLocation(task)}`
            : `已放行 ${task.name} · ${taskLocation(task)}`,
        }
      : {
          role: "status",
          type: "info",
          title: `已排队：${taskLocation(task)}`,
        };
  }
  if (!error) return;
  if (!isWriteRejection(error)) {
    return {
      role: "alert",
      type: "warning",
      title: "提交结果未知，请先查看任务列表",
    };
  }
  if (error.code === "GPU_REQUEST_EXCEEDS_LIMIT") {
    return {
      field: "requestedGpus",
      message: `${error.message}，单节点最多 ${error.details?.limit} 个`,
    };
  }
  const field = error.code === "INVALID_ARGUMENT" ? error.details?.field : null;
  if (field === "name" || field === "requestedGpus") {
    return { field, message: error.message };
  }
  return { role: "alert", type: "error", title: error.message };
}

export function changeFeedback(
  { task, operation }: TaskAction,
  result: TaskResponse<"TaskChange"> | undefined,
  error: Error | null,
): NotificationArgsProps & { canRetry?: boolean } {
  const action = operationLabels[operation];
  if (result) {
    const { name, status } = result.task;
    if (status === "CANCELING") {
      return {
        type: "info",
        role: "status",
        title: "已接受取消，正在清理集群对象",
      };
    }
    if (!result.changed) {
      return {
        type: "info",
        role: "status",
        title: `${name} 已是 ${status}，无变化`,
      };
    }
    return {
      type: "success",
      role: "status",
      title: `已${action} ${name}`,
    };
  }
  const description = `${action} ${taskLabel(task)}`;
  if (isWriteRejection(error)) {
    return { type: "error", title: error.message, description };
  }
  return {
    type: "warning",
    title: "操作结果未知",
    description,
    canRetry: true,
    duration: 0,
  };
}
