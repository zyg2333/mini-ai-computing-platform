import { QueryClientProvider, type QueryClient } from "@tanstack/react-query";
import type { ApiClient } from "./api/client";
import { SystemStatus } from "./SystemStatus";

type AppProps = {
  api: ApiClient;
  queryClient: QueryClient;
};

export default function App({ api, queryClient }: AppProps) {
  return (
    <QueryClientProvider client={queryClient}>
      <main>
        <img src="/platform.svg" alt="" width="72" height="72" />
        <h1>Mini AI Computing Platform</h1>
        <SystemStatus api={api} />
      </main>
    </QueryClientProvider>
  );
}
