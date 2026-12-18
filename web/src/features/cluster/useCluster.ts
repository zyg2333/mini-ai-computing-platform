import { useQuery, useQueryClient } from "@tanstack/react-query";
import type { ApiClient } from "../../api/client";

const clusterKey = ["cluster"];

export function useCluster(api: ApiClient) {
  const queryClient = useQueryClient();
  const cluster = useQuery({
    queryKey: clusterKey,
    queryFn: ({ signal }) => api.getCluster(signal),
    networkMode: "always",
    retry: false,
  });
  async function refreshCluster() {
    // 与任务列表相同：取消写操作之前发出的查询，避免复用它的结果。
    await queryClient.cancelQueries({ queryKey: clusterKey });
    await cluster.refetch();
  }

  return { cluster, refreshCluster };
}
