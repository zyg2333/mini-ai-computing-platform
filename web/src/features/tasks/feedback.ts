import type { NotificationArgsProps } from "antd";
import { ApiError } from "../../api/client";
import type { components } from "../../api/schema";

export function rejectedSubmission(error: Error | null) {
  if (!(error instanceof ApiError)) return;
  if (error.code === "GPU_REQUEST_EXCEEDS_LIMIT") {
    return {
      field: "requestedGpus",
      message: `${error.message}，单节点最多 ${error.details?.limit} 个`,
    };
  }
  if (error.code === "INVALID_ARGUMENT") {
    const field = error.details?.field;
    return {
      field: field === "name" || field === "requestedGpus" ? field : null,
      message: error.message,
    };
  }
}

export function changeFeedback(
  result: components["schemas"]["TaskChange"] | undefined,
  error: Error | null,
): NotificationArgsProps & { canRetry?: boolean } {
  if (result) {
    const { name, status } = result.task;
    if (!result.changed) {
      return {
        type: "info",
        role: "status",
        title: `${name} 已是 ${status}，无变化`,
      };
    }
    const action = status === "CANCELED" ? "取消" : "完成";
    return {
      type: "success",
      role: "status",
      title: `已${action} ${name}`,
    };
  }
  if (
    error instanceof ApiError &&
    (error.code === "STATE_CONFLICT" || error.code === "TASK_NOT_FOUND")
  ) {
    return { type: "error", title: error.message };
  }
  return {
    type: "warning",
    title: "操作结果未知",
    canRetry: true,
    duration: 0,
  };
}
