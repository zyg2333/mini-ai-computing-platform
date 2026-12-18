import { useMutation } from "@tanstack/react-query";
import { Alert, Button, Form, Input } from "antd";
import { useRef } from "react";
import {
  ApiError,
  type ApiClient,
  type TaskSubmission,
} from "../../api/client";
import { taskLocation } from "./display";

function rejectedSubmission(error: Error | null) {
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

export function SubmitTaskForm({
  api,
  refresh,
}: {
  api: ApiClient;
  refresh: () => void;
}) {
  // 连续两次提交可能早于 isPending 触发的下一次渲染。
  const submitting = useRef(false);
  const submission = useMutation({
    mutationFn: api.submitTask,
    retry: false,
    networkMode: "always",
    onSettled: (_, error) => {
      submitting.current = false;
      if (!rejectedSubmission(error)) refresh();
    },
  });
  const task = submission.data;
  const rejection = rejectedSubmission(submission.error);

  function fieldError(field: keyof TaskSubmission) {
    if (rejection?.field === field) {
      return { validateStatus: "error" as const, help: rejection.message };
    }
  }
  function submit(fields: TaskSubmission) {
    if (submitting.current) return;
    submitting.current = true;
    submission.mutate({
      ...fields,
      requestedGpus: fields.requestedGpus.replace(/^(-?)0+(?=\d)/, "$1"),
    });
  }
  return (
    <>
      <Form<TaskSubmission>
        name="submit-task"
        className="submit-task"
        layout="vertical"
        noValidate
        initialValues={{ name: "", requestedGpus: "1" }}
        onFinish={submit}
      >
        <Form.Item label="名称" name="name" {...fieldError("name")}>
          <Input
            placeholder="例如 train-v1"
            count={{
              strategy: (value) => Array.from(value).length,
              show: ({ count }) => `${count}/64`,
            }}
          />
        </Form.Item>
        <Form.Item
          label="申请 GPU 数"
          name="requestedGpus"
          {...fieldError("requestedGpus")}
        >
          <Input type="number" step="any" />
        </Form.Item>
        <Form.Item className="submit-action" label=" ">
          <Button
            block
            type="primary"
            autoInsertSpace={false}
            htmlType="submit"
            disabled={submission.isPending}
          >
            提交
          </Button>
        </Form.Item>
      </Form>
      {rejection?.field === null && (
        <Alert showIcon type="error" title={rejection.message} />
      )}
      {submission.isError && !rejection && (
        <Alert showIcon type="warning" title="提交结果未知，请先查看任务列表" />
      )}
      {task &&
        (task.status === "RUNNING" ? (
          <Alert
            showIcon
            role="status"
            type="success"
            title={`已放行 ${task.name} 到 ${taskLocation(task)}`}
          />
        ) : (
          <Alert
            showIcon
            role="status"
            type="info"
            title={`已排队：${taskLocation(task)}`}
          />
        ))}
    </>
  );
}
