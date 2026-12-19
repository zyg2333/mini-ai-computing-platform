#!/usr/bin/env bash
set -euo pipefail

platform=${1:?expected platform binary}
web_dir=${2:?expected web directory}

# 在启动前注册。Playwright 是唯一的后台任务，信号可能早于给 PID 变量赋值。
interrupt() {
    trap '' INT TERM HUP
    local runner=${!:-}
    if [[ -n $runner ]]; then
        kill -INT "$runner" 2>/dev/null || true
        wait "$runner" 2>/dev/null || true
    fi
    exit "$1"
}
trap 'interrupt 130' INT
trap 'interrupt 143' TERM
trap 'interrupt 129' HUP
tmp=
trap 'rm -rf -- "$tmp"' EXIT
tmp=$(mktemp -d)

# 独立进程组让 Playwright 只收到转发的 SIGINT，先关闭平台和工作进程再清理目录。
set -m
PLATFORM_BIN="$platform" WEB_DIST="$web_dir" E2E_DB="$tmp/platform.db" \
    web/node_modules/.bin/playwright test --config web/e2e --output "$tmp/results" &
wait "$!"
