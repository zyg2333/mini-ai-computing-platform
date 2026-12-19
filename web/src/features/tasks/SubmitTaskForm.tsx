import { useMutation } from "@tanstack/react-query";
import { Alert, Button, Form, Input } from "antd";
import { useRef } from "react";
import type { ApiClient, TaskSubmission } from "../../api/client";
import { isWriteRejection, submissionFeedback } from "./feedback";

export function SubmitTaskForm({
  api,
  refresh,
  onOpenTask,
}: {
  api: ApiClient;
  refresh: () => void;
  onOpenTask: (id: string) => void;
}) {
  // 连续两次提交可能早于 isPending 触发的下一次渲染。
  const submitting = useRef(false);
  const submission = useMutation({
    mutationFn: api.submitTask,
    retry: false,
    networkMode: "always",
    onSettled: (_, error) => {
      submitting.current = false;
      if (!isWriteRejection(error)) refresh();
    },
  });
  const feedback = submissionFeedback(submission.data, submission.error);

  function fieldError(field: keyof TaskSubmission) {
    if (feedback && "field" in feedback && feedback.field === field) {
      return { validateStatus: "error" as const, help: feedback.message };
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
      {feedback && "type" in feedback && (
        <Alert
          showIcon
          {...feedback}
          action={
            submission.data && (
              <Button
                type="link"
                size="small"
                autoInsertSpace={false}
                onClick={() => onOpenTask(submission.data.id)}
              >
                查看
              </Button>
            )
          }
        />
      )}
    </>
  );
}
