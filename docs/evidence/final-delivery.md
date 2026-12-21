# 交付前的干净环境复现

2026-12-21 在一台 WSL2 机器上从 GitHub 新克隆仓库。下文各项的 `bdfc503` 均指[候选提交 `bdfc5032608097e9fc487c0493289bfd58644e0d`](https://github.com/zyg2333/mini-ai-computing-platform/commit/bdfc5032608097e9fc487c0493289bfd58644e0d)（[主干 CI 通过](https://github.com/zyg2333/mini-ai-computing-platform/actions/runs/50749361244)）。本次所有结果均来自该提交，包括截图和离线核对。

## 环境与版本

- Ubuntu 24.04.4 LTS，Linux 6.6.87.2-microsoft-standard-WSL2，x86_64。Git 2.43.0、GNU Make 4.3、Bash 5.2.21、Go 1.27.5、Node.js 24.14.1、npm 11.11.0。
- Docker Engine 29.10.2，kind v0.33.0，Kubernetes v1.37.0，kubectl v1.37.4。使用本机已有的 Chromium Headless Shell 和 Docker 构建缓存。Go 构建缓存、模块缓存、npm 缓存及 Docker 数据卷均为本次新建。
- 非 kind 的原始输出保存在本机 `.local/reports/final-delivery/08/`。以下命令在 Bash 中执行，`T` 表示本次新建的临时目录。若本机使用代理，让 `localhost` 和 `127.0.0.1` 直连。

```bash
T=$(mktemp -d)
git clone --single-branch --branch main https://github.com/zyg2333/mini-ai-computing-platform.git "$T/repro"
cd "$T/repro"
git checkout --detach bdfc5032608097e9fc487c0493289bfd58644e0d
export GOCACHE="$T/go-build" GOMODCACHE="$T/go-mod" npm_config_cache="$T/npm"
git rev-parse HEAD 'v0.1.0^{commit}'
git merge-base --is-ancestor v0.1.0 HEAD
git diff --shortstat v0.1.0 HEAD
git status --porcelain
git describe --tags --always --dirty
```

基线 `v0.1.0` 指向 `f28b4b619c01d0e80dfe7758da7898c45f9d7e51`，是候选提交的祖先。两者相差 169 个文件，工作树干净。基线仅用于版本与差异对照。

| 构建路径 | 实测提交 | 控制台顶栏与判据 |
|---|---|---|
| `make run` 和 `make build` 后直接启动 | `bdfc503` | 均为 `v0.1.0-115-gbdfc503`，与 `git describe` 相同，无 `-dirty` |
| [Docker 快速开始](../../README.md#docker-路径) | `bdfc503` | 重建后显示 `v1.0.0`，来自构建参数 `VERSION`，不证明标签已存在 |
| kind 派发脚本 | `bdfc503` | 脚本自行编译，未注入版本，显示 `dev`。重启脚本不提供页面 |

## 构建与检查

在 `bdfc503` 上按下列顺序执行，最终各命令均退出 0。安装浏览器依赖时，非交互终端无法输入 sudo 密码，首次退出 1。项目作者在同一克隆、同一 npm 缓存下用 WSL2 交互终端重试成功，系统依赖均已安装。

| 命令 | 观察结果 | 本地原始输出 |
|---|---|---|
| `make deps` | 按锁文件安装 334 个包 | `deps.log` |
| `make check` | 静态检查、类型检查、Go 竞态测试、112 项前端测试、34 项 Node.js 测试和中断检查通过，重新生成的接口类型无差异 | `check.log` |
| `make smoke` | 健康检查、系统信息和首页均返回 200，SIGTERM 后退出 0 | `smoke.log` |
| `npm --prefix web run e2e:install` | 重试成功，无需新增系统包 | `e2e-install.log`、`e2e-install-retry.log` |
| `make e2e` | Chromium 在真实平台上验证完成 A 自动放行 C 和申请 0 个 GPU 的错误提示，1 项通过 | `e2e.log` |

## 三次独立演示

均在 `bdfc503` 上使用默认拓扑和策略。每次从空库启动，打开控制台确认任务为 0、全局空闲 6。第一轮通过 Playwright 逐步在 Chromium 中填写表单和点击按钮，后两轮在浏览器保持打开时调用[演示脚本](../../README.md#演示脚本)，对照自动刷新的任务表和槽位。

| 启动方式 | 操作与结果 | 本地原始输出 |
|---|---|---|
| `make run`，新克隆的默认库 | [AC-01 至 AC-04](../requirements.md#3-六个必测场景) 依次提交 A、B、C，申请 4、2、1 个 GPU。A 占满 node-a，B 占满 node-b，C 因总量不足排队。完成 A 后 C 自动占用 node-a 槽位 0，B 不变，空闲 3。提交 D 申请 0 个时显示“申请 GPU 数至少为 1”，仍只有 3 项任务 | `run.log`、`manual.log` |
| `make build` 后用 `$T/ac01-06.db` | `node scripts/demo.mjs --url http://127.0.0.1:8080` 连续通过 AC-01 至 AC-06。重复完成 A 和第二次取消 C 均为 `changed=false`。非法申请返回 400，完成和取消不存在的任务均返回 404。最终只有 B 运行，空闲 4 | `demo-ac01-06.log` |
| 用同一构建和 `$T/fragmented.db` | `node scripts/demo.mjs --url http://127.0.0.1:8080 --scenario fragmented` 通过。两节点各空闲 2，申请 4 的 X 排队，页面显示“资源碎片，全局空闲 4 个，单节点最多空闲 2 个” | `demo-fragmented.log` |

后两轮分别执行 `.local/bin/platform --db "$db" --web-dir web/dist --addr 127.0.0.1:8080`，将 `db` 设为表中的新路径。**切换前等上一进程退出并释放 8080**。首次切换过早，端口仍被占用（`platform-six.log`），该次未计入结果。停止原进程后用上表的新库重跑。

## Docker 持久化

在 `bdfc503` 上照抄 README 构建命令，启动时仅将卷名换成本次专用的新名称。首次 curl 探测经代理返回 502，改为直连回环地址后健康检查通过。复跑时换用未占用的卷名，以下示例用 `$T` 保存待比较的响应。

```bash
docker build --build-arg VERSION=v1.0.0 -t mini-ai-computing-platform .
VOLUME=mini-ai-data-08-202612210723
url=http://127.0.0.1:8080
docker run -d --name mini-ai -p 127.0.0.1:8080:8080 -v "$VOLUME:/data" mini-ai-computing-platform
curl -fsS --retry 8 --retry-all-errors --retry-delay 1 "$url/healthz"
curl -fsS "$url/api/tasks"
node scripts/demo.mjs --url http://127.0.0.1:8080
curl -fsS "$url/api/tasks" > "$T/tasks.json"
id=$(node -p "require('$T/tasks.json').items.find(t=>t.name==='B').id")
curl -fsS "$url/api/tasks/$id" > "$T/before.json"
docker stop mini-ai
docker rm mini-ai
docker run -d --name mini-ai -p 127.0.0.1:8080:8080 -v "$VOLUME:/data" mini-ai-computing-platform
curl -fsS --retry 8 --retry-all-errors --retry-delay 1 "$url/healthz"
curl -fsS "$url/api/tasks/$id" > "$T/after.json"
cmp "$T/before.json" "$T/after.json"
docker stop mini-ai
docker rm mini-ai
```

首次查询为空，六场景全部通过。容器 ID 从 `acefb69d93a4` 变为 `395187131be0`。按原 ID `7983322e-91b3-4491-8e7e-0946fc341f12` 查回 B，详情含事件逐字节相同。页面仍显示 B 在 node-b 槽位 0–1 运行、A 已完成、C 已取消。两个容器均以 UID 65532 运行，停止时退出 0。验证后删除本次容器和卷。原始记录见 `docker-build.log`、`docker.log`、`docker-tasks.json`、`docker-before.json` 和 `docker-after.json`。

## 调度与文档

- **调度基准**（`bdfc503`）。运行 `make bench-sched`，将 `bench-sched.md` 与本机留存的 `.local/reports/scheduling-benchmark.md` 用 `cmp` 比较，逐字节一致。与[基准证据](scheduling-benchmark.md#大任务等待)对照，4+2 拓扑、ρ=0.8 的 5 个种子中，严格先来、可运行优先、节点保护的大任务最长等待分别为 241.412、201.075、133.608 秒。
- **入口层**（`bdfc503`）。检索的 `08K` 和 `09K` 分别指 Kubernetes 派发与重启对账阶段，`S1′` 指未记录 UID 且已在删除中的同名 Job。检查 README、使用指南、验证对照表、AI 使用说明和 Kubernetes 设计说明开头至「0. 读法与环境」之前，匹配数为 0（`entry-awk.log`）。
- **[核心逻辑导读](../../README.md#核心逻辑导读)**（`bdfc503`）。逐行打开六行导读的源码位置，9 个函数和 14 个测试均落在相应声明。最后两行分别有 2 个和 3 个入口。表外的 `Reconcile` 仅由可行性验证命令调用。按名执行 14 项 Go 竞态测试，另运行 `go test -count=1 -v ./internal/jobmanifest` 核对 Job YAML，均通过（`guide.log`、`guide-tests.log`、`jobmanifest.log`）。

```bash
{ cat README.md docs/{guide,verification,ai-usage}.md
  sed '/^## 0\. 读法与环境/,$d' docs/k8s-design.md
} | awk '/08K|09K|S1′/{n++} END {print n+0; exit n!=0}'
```

## 从零建群

在 `bdfc503` 上按 [README](../../README.md#本机-kubernetes-模式) 完成 `make deps`、`make build`，确认没有同名集群。专用配置位于新克隆中。沿用[可行性验证中的镜像摘要](k8s-gate.md#镜像导入)，使用 `kindest/node:v1.37.0` 和 `busybox:latest`。以下两项实测在同一集群先后执行，各有独立空库。

```bash
kind get clusters
export KUBECONFIG="$PWD/.local/k8s-gate.kubeconfig"
kubectl config set current-context kind-mini-ai-gate
scripts/kind/up.sh
scripts/kind/setup-gpu.sh
scripts/kind/verify.sh
scripts/kind/test-dispatch.sh "$(date +%Y%m%d%H%M%S)"
scripts/kind/test-restart.sh "$(date +%Y%m%d%H%M%S)"
```

BusyBox 多架构导入缺少镜像内容，`up.sh` 自动改用 linux/amd64 归档和原始索引，三个节点的镜像摘要核对通过。控制面和两个工作节点均为 Ready，工作节点分别登记 4、2 个模拟 GPU。建群原始输出见 `.local/reports/final-delivery/08/kind-up.log`。下文运行编号取自本机时间（UTC−06:00），事件时刻使用 UTC。

### 派发、回写与取消

实测提交 `bdfc503`。[派发实验](k8s-dispatch.md#复跑)运行编号 `20261221012913`，原始目录 `.local/reports/k8s-dispatch/20261221012913/`。外层终端会话提前结束，原脚本继续运行。该轮 `run.log` 记录了核对通过、清理完成和脚本退出 0。

| 场景 | 观察结果 | 目录内的核对入口 |
|---|---|---|
| 额度放行 | 先后放行 4、2 个 GPU，第三项申请 1 个，因剩余额度为 0 排队 | `full.json`、`one.json` |
| 成功 | `success` 在 `mini-ai-gate-worker2` 启动。07:30:27 回写 COMPLETED，归还 2 个额度，剩余 6。成功 Job 的 300 秒 TTL 到期后 8.669 秒收到删除通知 | `success.observed.json`、`COMPLETED.quota.json`、`jobs.jsonl`、`success.final.json` |
| 超时 | `deadline-A` 已放行但 Pod Pending。从 Job 启动计时到失败约 124.866 秒，原因为 `DeadlineExceeded`。其结束时刻与 `deadline-B` 的放行时刻相同，剩余额度 3 | `deadline.start.json`、`deadline-A.observed.json`、`FAILED.json`、`FAILED.quota.json`、`promoted.json` |
| 取消 | 首次和重试均返回 202，`changed` 从 true 变为 false，取消中仍占 2 个额度。07:32:35.241 发起取消，收到 Pod 和 Job 删除通知后于 07:32:41.952 首次从详情看到 CANCELED，耗时 6.711 秒。再次取消返回 200、`changed=false`，仅归还一次 | `accepted.json`、`cancel.during.json`、`repeated.json`、`poll.jsonl` 第 351 行、`CANCELED.json`、`again.json` |

[控制台实拍](../images/kubernetes-running.png)来自 `bdfc503`。在派发脚本输出临时网址后用 Chromium 打开，截图中任务表更新于本机 01:29:31。`success · 7f3152c5` 同行显示“已放行”和“Pod Running”，对应 `success.observed.json` 的任务 ID 和执行阶段。此时占用 2、剩余 4，另三行是已取消的额度放行样例。

### 重启对账

实测提交 `bdfc503`。[重启实验](k8s-reconcile.md#复跑)运行编号 `20261221013553`，原始目录 `.local/reports/k8s-reconcile/20261221013553/`。脚本退出 0。

| 场景 | 观察结果 | 目录内的核对入口 |
|---|---|---|
| 同名认领 | C 的 Pod 运行后停止平台，在实验库清除 UID、Pod 观测和相应事件。重启后在 Job 完成前认领原 UID `586a42ed-0255-4474-b85c-24e280a2a107`，C 完成后额度恢复到 6 | `C.original.json`、`C.injected.json`、`C.claimed.json`、`C.completed.quota.json` |
| 停机期间完成 | A、B 各申请 4。A 运行、B 排队时于 07:37:05 强杀平台。A 在 07:38:09 出现 Complete 条件。等 Pod 消失、Job 只剩平台的删除保护后，于 07:43:17.771 重启。A 的完成与 B 的唯一一次放行均记在 07:43:17.895439742，重启后 141 毫秒收到原 Job 删除通知。取消 B 后占用归零 | `stopped.json`、`protected.json`、`restart.json`、`completed.json`、`promoted.json`、`final.quota.json` |
| 外部删除 | D 的 Job 已在删除中、没有终态条件，Pod 仍运行。D 保持 RUNNING 并占 2 个额度。取消返回 202，Job 和 Pod 清空后 D 为 CANCELED，只归还一次，无重派 | `D.observed.json`、`D.observed.task.json`、`D.observed.quota.json`、`D.cancel.json`、`D.final.json`、`D.final.quota.json` |

## 归档与离线核对

两项实测均通过。把两个运行目录按原路径、原编号复制到长期工作区，派发 46 个文件、重启 60 个文件，重放前后用 `diff -qr` 与新克隆中的原件对比，均无差异。核对了 `run.log` 中的脚本摘要和派发时的前端资源摘要。确认专用命名空间无 Job 和 Pod 后执行 `scripts/kind/clean.sh`，删除本次集群。

下列命令使用 `bdfc503` 的脚本，在有原始目录的仓库根目录执行。两个核对器均通过，含原始记录在内的离线重放分别通过 9 项和 117 项。原始输出不随仓库分发。新克隆可按上文建群复跑，再把目录名换成新生成的运行编号。

```bash
dispatch=.local/reports/k8s-dispatch/20261221012913
restart=.local/reports/k8s-reconcile/20261221013553
sha256sum -c "$dispatch/platform-modules.sha256"
node scripts/kind/check-dispatch.mjs "$dispatch"
node scripts/kind/test-dispatch-replay.mjs "$dispatch"
node scripts/kind/check-restart.mjs "$restart"
node scripts/kind/test-restart-replay.mjs "$restart"
```

## 未验证项

只在这台 WSL2 机器的新克隆上复现。未验证 macOS、原生 Windows、真实 GPU 或多副本运行。同名认领使用数据库状态注入，未在 Job 创建和 UID 回写之间的真实窗口强杀平台，也未实测[人工 PATCH](../../README.md#人工恢复)。从 `v1.0.0` 标签重新构建后的版本一致性留到推送标签后核对。
