import { useState } from "react";
import type { ApiClient, TaskQuery } from "../../api/client";
import type { components } from "../../api/schema";
import { useFreshQuery } from "../../lib/useFreshQuery";
import type { Task } from "./display";

export type TaskListView = Required<
  Pick<TaskQuery, "page" | "sort" | "order">
> & {
  status?: Task["status"];
};

type DisplayedPage = {
  view: TaskListView;
  data: components["schemas"]["TaskList"];
  dataUpdatedAt: number;
};

export function useTasks(api: ApiClient) {
  const [view, requestView] = useState<TaskListView>({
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
  // 切换查询键时，旧行、筛选条件、排序和页码一起保留到新请求成功。
  // 即使请求失败，重新加载仍指向目标视图。
  const [shown, setShown] = useState<DisplayedPage>();
  if (query.data && !query.isError && !query.isFetching) {
    const { data, dataUpdatedAt } = query;
    const last = Math.ceil(data.total / data.pageSize);
    if (data.items.length === 0 && last > 0 && view.page > last) {
      requestView({ ...view, page: last });
    } else if (
      shown?.view !== view ||
      shown.data !== data ||
      shown.dataUpdatedAt !== dataUpdatedAt
    ) {
      setShown({ view, data, dataUpdatedAt });
    }
  }
  const tasks = {
    data: shown?.data,
    dataUpdatedAt: shown?.dataUpdatedAt ?? 0,
    isError: query.isError,
    isRefetchError: query.isError && !!shown,
    isFetching: query.isFetching,
    loading: !query.isError && query.isFetching && shown?.view !== view,
    refetch: query.refetch,
  };
  function setView(changes: Partial<TaskListView>) {
    // 请求过程中接续用户刚选的条件，失败后从当前可见的条件继续操作。
    const base = query.isError && shown ? shown.view : view;
    const next = { ...base, ...changes };
    if (
      next.page === view.page &&
      next.status === view.status &&
      next.sort === view.sort &&
      next.order === view.order
    ) {
      // 重选刚失败的目标不会改变查询键，需显式重试。
      if (query.isError) void query.refetch();
      return;
    }
    requestView(next);
  }
  return { tasks, refreshTasks: refresh, view: shown?.view ?? view, setView };
}
