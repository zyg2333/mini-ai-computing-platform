import { useState } from "react";
import type { ApiClient, TaskQuery } from "../../api/client";
import { useFreshQuery } from "../../lib/useFreshQuery";
import type { Task } from "./display";

export type TaskListView = Required<
  Pick<TaskQuery, "page" | "sort" | "order">
> & {
  status?: Task["status"];
};

export function useTasks(api: ApiClient) {
  const [view, setView] = useState<TaskListView>({
    page: 1,
    sort: "submitted",
    order: "desc",
  });
  const params: TaskQuery = {
    ...view,
    pageSize: 20,
    status: view.status ? [view.status] : undefined,
  };
  const { query, refresh } = useFreshQuery({
    scope: "tasks",
    params: [params],
    queryFn: ({ signal }) => api.listTasks(params, signal),
  });
  // 重新进入某一页时，等本次请求结束再判断，避免根据缓存的空页跳转。
  if (query.isSuccess && !query.isFetching && query.data.items.length === 0) {
    const last = Math.ceil(query.data.total / query.data.pageSize);
    if (last > 0 && view.page > last) setView({ ...view, page: last });
  }
  return { tasks: query, refreshTasks: refresh, view, setView };
}
