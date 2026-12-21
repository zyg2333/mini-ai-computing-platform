import { QueryClientProvider, type QueryClient } from "@tanstack/react-query";
import { ConfigProvider } from "antd";
import zhCN from "antd/locale/zh_CN";
import type { ApiClient } from "./api/client";
import { Console } from "./Console";

type AppProps = {
  api: ApiClient;
  queryClient: QueryClient;
};

// 文字与占位符对白底至少 4.5:1，输入框边框至少 3:1（WCAG 2.2 AA）。
// 成功色和警告色不在这里修改，以免波及其他控件。
const inputBorder = { colorBorder: "#8c90a6" };

const theme = {
  token: {
    colorPrimary: "#5046cc",
    colorText: "#171932",
    colorBgLayout: "#f8f9fd",
    colorBorderSecondary: "#e3e5ef",
    colorLink: "#5046cc",
    // 默认由链接色推出更浅的悬停色（对白底 2.59），改为加深。
    colorLinkHover: "#3f37a8",
    colorLinkActive: "#342d8f",
    colorError: "#b42338",
    colorTextPlaceholder: "#6b7088",
    fontFamily: "system-ui, sans-serif",
    borderRadius: 8,
  },
  // 只加深输入类控件的边框，默认按钮等沿用全局边框色。
  components: {
    Input: inputBorder,
    InputNumber: inputBorder,
    Select: inputBorder,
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
