#!/usr/bin/env bash
set -euo pipefail

launcher=$(realpath "$(dirname "$0")/e2e.sh")
tmp=$(mktemp -d)
trap 'rm -rf "$tmp"' EXIT
cd "$tmp"

# 替身进程即使漏收信号也会自行结束，无需安装浏览器。
runner=web/node_modules/.bin/playwright
mkdir -p "$(dirname "$runner")"
printf '#!/bin/sh\nexec sleep 2\n' >"$runner"
chmod +x "$runner"

# 在启动后台进程后的第一个命令边界发信号，避免靠 sleep 猜测中断时机。
cat >interrupt.bash <<'EOF'
trap 'if [[ -n ${!:-} ]]; then
    trap - DEBUG
    echo "$!" >runner.pid
    kill -s "$signal" "$BASHPID"
fi' DEBUG
EOF

# 后台运行 make 时父进程可能忽略 SIGINT，Bash 无法捕获启动时已忽略的信号。
reset_signals=()
if env --default-signal=INT,TERM,HUP true 2>/dev/null; then
    reset_signals=(--default-signal=INT,TERM,HUP)
fi

for signal in INT TERM HUP; do
    mkdir run
    status=0
    env "${reset_signals[@]}" TMPDIR="$tmp/run" BASH_ENV="$tmp/interrupt.bash" signal="$signal" \
        "$launcher" platform web/dist || status=$?
    if kill -0 "$(<runner.pid)" 2>/dev/null; then
        echo "$signal left the runner alive" >&2
        exit 1
    fi
    expected=$((128 + $(kill -l "$signal")))
    if (( status != expected )); then
        echo "$signal returned $status, expected $expected" >&2
        exit 1
    fi
    rmdir run
done
