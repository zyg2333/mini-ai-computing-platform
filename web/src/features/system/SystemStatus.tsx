import type { ApiClient } from "../../api/client";
import { useSystem } from "./useSystem";

export function SystemStatus({ api }: { api: ApiClient }) {
  const { data, error, status } = useSystem(api);

  return (
    <p
      className="system-status"
      role="status"
      aria-label="后端连接状态"
      data-state={status}
    >
      {status === "pending" && <span>加载中</span>}
      {status === "error" && (
        <>
          <span>连接失败</span> · {error.message}
        </>
      )}
      {status === "success" && (
        <>
          <span>已连接</span> · 版本 {data.version} · schema v
          {data.schemaVersion}
        </>
      )}
    </p>
  );
}
