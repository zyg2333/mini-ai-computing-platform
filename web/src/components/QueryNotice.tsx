import type { UseQueryResult } from "@tanstack/react-query";
import { Button } from "antd";

type NoticeQuery = Pick<
  UseQueryResult,
  "isError" | "isRefetchError" | "dataUpdatedAt" | "isFetching" | "refetch"
>;

/** 查询失败时说明正在显示的数据，并只重新获取这一块。 */
export function QueryNotice({ query }: { query: NoticeQuery }) {
  if (!query.isError) return null;
  return (
    <div role="alert">
      <span>
        {query.isRefetchError
          ? `未能更新，以下为 ${new Date(query.dataUpdatedAt).toTimeString().slice(0, 8)} 的数据`
          : "加载失败"}
      </span>
      <Button
        type="link"
        disabled={query.isFetching}
        onClick={() => void query.refetch()}
      >
        重新加载
      </Button>
    </div>
  );
}
