import { useQuery } from "@tanstack/react-query";
import type { ApiClient } from "../../api/client";

export function useSystem(api: ApiClient) {
  return useQuery({
    queryKey: ["system"],
    queryFn: ({ signal }) => api.getSystem(signal),
    // 浏览器报告离线时，本机的后端仍可能可用。
    networkMode: "always",
    // 连通检查要及时报告失败，下一轮轮询会探测服务是否恢复。
    refetchInterval: 5000,
    retry: false,
  });
}
