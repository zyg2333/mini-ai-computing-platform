import { Tag } from "antd";
import { quotaStatusLabels, statusColors, type Task } from "./display";

export function TaskStatusTag({
  status,
  kubernetes,
}: {
  status: Task["status"];
  kubernetes: boolean;
}) {
  const { color, background } = statusColors[status];
  return (
    <Tag
      style={{
        color,
        background,
        // 边框只起装饰作用，状态由文字表达。
        borderColor: `color-mix(in srgb, ${color} 25%, ${background})`,
      }}
    >
      {kubernetes ? quotaStatusLabels[status] : status}
    </Tag>
  );
}
