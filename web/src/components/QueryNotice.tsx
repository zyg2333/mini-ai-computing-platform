import type { UseQueryResult } from "@tanstack/react-query";
import { Button } from "antd";
import type { ReactNode } from "react";

type NoticeQuery = Pick<
  UseQueryResult,
  "isError" | "isRefetchError" | "dataUpdatedAt" | "isFetching" | "refetch"
>;

function localClock(timestamp: number) {
  return new Date(timestamp).toTimeString().slice(0, 8);
}

/** 标题旁显示成功时间，失败时由下方提示说明数据时间。 */
export function QueryTime({
  query,
}: {
  query: Pick<NoticeQuery, "isError" | "dataUpdatedAt">;
}) {
  if (query.isError || !query.dataUpdatedAt) return null;
  const time = localClock(query.dataUpdatedAt);
  return (
    <time className="query-time" dateTime={time}>
      更新于 {time}
    </time>
  );
}

/** 查询失败时说明正在显示的数据，并只重新获取这一块。 */
export function QueryNotice({ query }: { query: NoticeQuery }) {
  if (!query.isError) return null;
  return (
    <div role="alert">
      <span>
        {query.isRefetchError
          ? `未能更新，以下为 ${localClock(query.dataUpdatedAt)} 的数据`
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

/**
 * 刷新失败、仍在显示旧数据的区块在标题旁写明“已过时”。文字保持原有对比度，
 * 过时不只靠颜色或透明度表达。
 */
export function StaleMark() {
  return <span className="stale-mark">已过时</span>;
}

/**
 * 区块标题。“已过时”与标题同行，但不在标题元素内，区块的无障碍名称只取标题。
 */
export function BlockTitle({
  stale,
  children,
}: {
  stale: boolean;
  /** 标题元素本身，带有区块引用的 id。 */
  children: ReactNode;
}) {
  return (
    <div className="block-title">
      {children}
      {stale && <StaleMark />}
    </div>
  );
}
