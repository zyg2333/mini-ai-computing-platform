import {
  type QueryFunction,
  type SkipToken,
  useQuery,
  useQueryClient,
} from "@tanstack/react-query";

/**
 * 查询键为 `[scope, ...params]`，失败后等下一轮轮询或手动重新加载。
 *
 * `refresh` 用于写操作之后：先取消这一范围内此前发出、尚未返回的请求，再重新
 * 获取正在显示的那一项，避免复用写操作之前的结果。它不读取创建它时的参数，
 * 所以写操作期间参数变了，或者查询停用了，刷新的仍是当时显示的内容；
 * 没有显示的查询不发请求。
 */
export function useFreshQuery<T>({
  scope,
  params = [],
  queryFn,
  enabled = true,
}: {
  scope: string;
  params?: unknown[];
  queryFn: QueryFunction<T> | SkipToken;
  enabled?: boolean;
}) {
  const queryClient = useQueryClient();
  const query = useQuery({
    queryKey: [scope, ...params],
    queryFn,
    enabled,
    networkMode: "always",
    // TanStack Query 默认在标签页隐藏时暂停轮询。
    refetchInterval: 5000,
    retry: false,
  });
  async function refresh() {
    await queryClient.cancelQueries({ queryKey: [scope] });
    await queryClient.refetchQueries({ queryKey: [scope], type: "active" });
  }
  // 尚无成功结果时，重新请求会暂时回到 pending。保留失败提示直到成功，
  // 避免每次轮询都把提示换回骨架屏，或提前取消上一页的调暗。
  const isError =
    query.isError || (query.isPending && query.errorUpdateCount > 0);
  return {
    query: {
      data: query.data,
      dataUpdatedAt: query.dataUpdatedAt,
      isPending: query.isPending && !isError,
      isError,
      isRefetchError: query.isRefetchError,
      isFetching: query.isFetching,
      refetch: query.refetch,
    },
    refresh,
  };
}

export type FreshQuery<T> = ReturnType<typeof useFreshQuery<T>>["query"];
