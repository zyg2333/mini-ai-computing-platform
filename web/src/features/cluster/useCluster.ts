import type { ApiClient } from "../../api/client";
import { useFreshQuery } from "../../lib/useFreshQuery";

export function useCluster(api: ApiClient) {
  const { query, refresh } = useFreshQuery({
    queryKey: ["cluster"],
    queryFn: ({ signal }) => api.getCluster(signal),
  });
  return { cluster: query, refreshCluster: refresh };
}
