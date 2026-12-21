import { Badge, Card, Skeleton, Table, type TableColumnsType } from "antd";
import { useId } from "react";
import type { components } from "../../api/schema";
import { QueryNotice, StaleMark } from "../../components/QueryNotice";
import type { FreshQuery } from "../../lib/useFreshQuery";
import { type Cluster, isQuotaCluster } from "./useCluster";

type ObservedNode = components["schemas"]["ObservedNode"];

const readyColor = "#2f7d12";

// 名称列吸收剩余宽度并可断行，其余列按内容取宽。
const columns: TableColumnsType<ObservedNode> = [
  {
    title: "节点",
    dataIndex: "name",
    width: "100%",
    render: (name: string) => <span className="node-name">{name}</span>,
  },
  {
    title: "Ready",
    dataIndex: "ready",
    // 主题的成功色对白底不足 3:1，Ready 圆点单独加深；NotReady 用主题错误色。
    render: (ready: boolean) =>
      ready ? (
        <Badge color={readyColor} text="Ready" />
      ) : (
        <Badge status="error" text="NotReady" />
      ),
  },
  {
    title: "可分配 GPU",
    dataIndex: "allocatableGpus",
    align: "right",
  },
  {
    title: "合格",
    dataIndex: "eligible",
    align: "center",
    render: (eligible: boolean) => (eligible ? "是" : "否"),
  },
];

/** 当天只显示时刻，跨天时补上日期，避免把旧观测误读为刚刚发生。 */
function observedText(iso: string) {
  const at = new Date(iso);
  const time = at.toTimeString().slice(0, 8);
  if (at.toDateString() === new Date().toDateString()) return time;
  const date = [
    at.getFullYear(),
    String(at.getMonth() + 1).padStart(2, "0"),
    String(at.getDate()).padStart(2, "0"),
  ].join("-");
  return `${date} ${time}`;
}

/** Kubernetes 模式的资源视图：带平台 GPU 节点标签的节点，以及平台最近一次观测它们的时间。 */
export function NodeQuota({ query }: { query: FreshQuery<Cluster> }) {
  const id = useId();
  const data = query.data && isQuotaCluster(query.data) ? query.data : null;
  const stale = data !== null && query.isRefetchError;
  return (
    <section className="node-quota" aria-labelledby={id}>
      <Card
        className={stale ? "stale" : undefined}
        title={
          <div className="block-title">
            <h2 id={id}>节点</h2>
            {stale && <StaleMark />}
          </div>
        }
        extra={
          data && (
            <time className="query-time" dateTime={data.observedAt}>
              观测于 {observedText(data.observedAt)}
            </time>
          )
        }
      >
        <QueryNotice query={query} />
        {query.isPending && <Skeleton active title={false} />}
        {data && (
          <Table<ObservedNode>
            rowKey="name"
            size="middle"
            rowClassName={(node) => (node.eligible ? "" : "node-ineligible")}
            columns={columns}
            dataSource={data.nodes}
            pagination={false}
            locale={{ emptyText: "未观测到 GPU 节点" }}
          />
        )}
      </Card>
    </section>
  );
}
