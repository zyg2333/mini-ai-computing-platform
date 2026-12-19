import type { ApiClient } from "../../api/client";
import { useFreshQuery } from "../../lib/useFreshQuery";

export function useTasks(api: ApiClient) {
  const { query, refresh } = useFreshQuery({
    scope: "tasks",
    queryFn: ({ signal }) => api.listTasks(signal),
  });
  return { tasks: query, refreshTasks: refresh };
}
