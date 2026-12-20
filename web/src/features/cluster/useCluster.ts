import type { ApiClient } from "../../api/client";
import type { components } from "../../api/schema";
import { useFreshQuery } from "../../lib/useFreshQuery";

export type Cluster = components["schemas"]["Cluster"];
export type SlotCluster = components["schemas"]["SlotCluster"];
export type QuotaCluster = components["schemas"]["QuotaCluster"];

/** Kubernetes 模式返回额度形态，模拟模式返回槽位形态。 */
export function isQuotaCluster(cluster: Cluster): cluster is QuotaCluster {
  return "totalAllocatable" in cluster;
}

export function useCluster(api: ApiClient) {
  const { query, refresh } = useFreshQuery({
    scope: "cluster",
    queryFn: ({ signal }) => api.getCluster(signal),
  });
  return { cluster: query, refreshCluster: refresh };
}
