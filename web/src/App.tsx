import { QueryClientProvider, type QueryClient } from "@tanstack/react-query";
import { ConfigProvider } from "antd";
import zhCN from "antd/locale/zh_CN";
import type { ApiClient } from "./api/client";
import { Console } from "./Console";

type AppProps = {
  api: ApiClient;
  queryClient: QueryClient;
};

const theme = {
  token: {
    colorPrimary: "#5046cc",
    colorText: "#171932",
    colorBgLayout: "#f8f9fd",
    colorBorderSecondary: "#e3e5ef",
    fontFamily: "system-ui, sans-serif",
    borderRadius: 8,
  },
};

export default function App({ api, queryClient }: AppProps) {
  return (
    <QueryClientProvider client={queryClient}>
      <ConfigProvider locale={zhCN} theme={theme}>
        <Console api={api} />
      </ConfigProvider>
    </QueryClientProvider>
  );
}
