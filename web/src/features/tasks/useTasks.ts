import { useQuery, useQueryClient } from "@tanstack/react-query";
import type { ApiClient } from "../../api/client";

const taskListKey = ["tasks"];

export function useTasks(api: ApiClient) {
  const queryClient = useQueryClient();
  const tasks = useQuery({
    queryKey: taskListKey,
    queryFn: ({ signal }) => api.listTasks(signal),
    networkMode: "always",
    retry: false,
  });
  async function refreshTasks() {
    // 首次查询还没有缓存时，直接 refetch 会复用提交前的请求。
    await queryClient.cancelQueries({ queryKey: taskListKey });
    await tasks.refetch();
  }

  return { tasks, refreshTasks };
}
