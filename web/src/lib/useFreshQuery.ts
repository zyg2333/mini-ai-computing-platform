import {
  type QueryFunction,
  type SkipToken,
  useQuery,
  useQueryClient,
} from "@tanstack/react-query";

/**
 * 查询键为 `[scope, ...params]`，失败不自动重试。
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
    retry: false,
  });
  async function refresh() {
    await queryClient.cancelQueries({ queryKey: [scope] });
    await queryClient.refetchQueries({ queryKey: [scope], type: "active" });
  }
  return { query, refresh };
}
