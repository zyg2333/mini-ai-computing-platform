import { useQuery } from "@tanstack/react-query";
import type { ApiClient } from "./api/client";

function useSystem(api: ApiClient) {
  return useQuery({
    queryKey: ["system"],
    queryFn: ({ signal }) => api.getSystem(signal),
    refetchInterval: 5000,
    retry: false,
  });
}

export function SystemStatus({ api }: { api: ApiClient }) {
  const { data, error, status } = useSystem(api);

  return (
    <p role="status" aria-label="后端连接状态" data-state={status}>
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
