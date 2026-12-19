import { skipToken } from "@tanstack/react-query";
import type { ApiClient } from "../../api/client";
import { useFreshQuery } from "../../lib/useFreshQuery";

/** 抽屉关闭后保留缓存，供退出动画显示；关闭期间不发请求。 */
export function useTaskDetail(
  api: ApiClient,
  id: string | null,
  open: boolean,
) {
  const { query, refresh } = useFreshQuery({
    scope: "task",
    params: [id],
    queryFn: id ? ({ signal }) => api.getTask(id, signal) : skipToken,
    enabled: open,
  });
  return { detail: query, refreshDetail: refresh };
}
