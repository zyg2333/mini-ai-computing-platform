import { defineConfig } from "@playwright/test";

export default defineConfig({
  webServer: {
    cwd: "../..",
    command:
      'exec "$PLATFORM_BIN" --addr 127.0.0.1:0 --db "$E2E_DB" --web-dir "$WEB_DIST"',
    // 直接读取监听成功后打印的地址，避免先探测空闲端口再启动的竞争。
    wait: { stderr: / addr=(?<PLATFORM_ADDR>127\.0\.0\.1:\d+) / },
    // 平台在 cmd/platform/main.go 中给 HTTP 关停留了 5 秒，再给进程退出留 1 秒。
    gracefulShutdown: { signal: "SIGTERM", timeout: 6000 },
  },
});
