import { Tag } from "antd";
import { quotaStatusLabels, statusColors, type Task } from "./display";

export function TaskStatusTag({
  status,
  kubernetes,
}: {
  status: Task["status"];
  kubernetes: boolean;
}) {
  return (
    <Tag color={statusColors[status]}>
      {kubernetes ? quotaStatusLabels[status] : status}
    </Tag>
  );
}
