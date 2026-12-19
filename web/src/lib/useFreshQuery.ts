import {
  type QueryFunction,
  type QueryKey,
  type SkipToken,
  useQuery,
  useQueryClient,
} from "@tanstack/react-query";

/**
 * 查询失败不自动重试。`refresh` 用于写操作之后：先取消此前发出、尚未返回的
 * 请求，再重新获取，避免复用写操作之前的结果。查询停用时不发请求。
 */
export function useFreshQuery<T>({
  queryKey,
  queryFn,
  enabled = true,
}: {
  queryKey: QueryKey;
  queryFn: QueryFunction<T> | SkipToken;
  enabled?: boolean;
}) {
  const queryClient = useQueryClient();
  const query = useQuery({
    queryKey,
    queryFn,
    enabled,
    networkMode: "always",
    retry: false,
  });
  async function refresh() {
    if (!enabled || typeof queryFn !== "function") return;
    await queryClient.cancelQueries({ queryKey, exact: true });
    await query.refetch();
  }
  return { query, refresh };
}
