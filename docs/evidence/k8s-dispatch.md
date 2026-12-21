# Kubernetes 模式的派发、回写和取消

08K 指平台派发、回写与取消阶段，09K 指后续的[重启对账阶段](k8s-reconcile.md)。三位数字是本地运行编号。001–008 对应平台实验（`.local/reports/k8s-dispatch/`），071–073 对应 Kubernetes 可行性验证（下称门禁，`.local/reports/k8s-gate/`）。除截图标注的本地时间外，时间均为 UTC。

[REQ-021](../requirements.md#5-深入方向--optional) 的本机集成实验。2026-12-20 用 [07 工单](../../.scratch/k8s-dispatch/issues/07-kind-evidence-and-k8s-mode-release.md) 的平台进程在专用 kind 集群采集。模拟 GPU 只验证按数量调度。本轮平台连续运行。

## 复跑

在仓库根目录用 Bash 执行。需要 Go 1.27+、Node.js 24+、GNU Make、Docker、kind、kubectl 和[门禁的本地镜像](k8s-gate.md#从零复跑)。本次为 kind v0.33.0、Kubernetes v1.37.0、kubectl v1.37.4、Go 1.27.5、Node.js 24.14.1。按 [README](../../README.md#本机-kubernetes-模式) 执行到 `verify.sh`，保留专用集群和同一个终端的 `KUBECONFIG`，不要同时运行其他平台进程。

```bash
run=$(date +%Y%m%d%H%M%S)
scripts/kind/test-dispatch.sh "$run"
sha256sum -c ".local/reports/k8s-dispatch/$run/platform-modules.sha256"
node scripts/kind/check-dispatch.mjs ".local/reports/k8s-dispatch/$run"
node scripts/kind/test-dispatch-replay.mjs ".local/reports/k8s-dispatch/$run"
node --test scripts/kind/dispatch-cleanup.test.mjs
go test ./internal/k8s -run '^TestObserverPatchesOnlyAfterCompletionCommits$' -count=1
```

- [入口](../../scripts/kind/test-dispatch.sh)只接受未用过的至少三位数字。脚本核对当前上下文，向本地 kind 重新取得专用凭据，检查所有可列举的命名空间资源中没有 `mini-ai-platform.io/managed-by=mini-ai-platform` 的对象。前后均执行门禁条件 1 校验。平台二进制、凭据和空数据库在临时目录，原始证据在 `.local/reports/k8s-dispatch/<编号>/`。001 只调试了额度场景。下文四条路径的原始时间线取自 002，独立审查修复后用 006 复跑。各轮 `run.log` 开头的脚本摘要对应启动时的版本。
- 09K 抽出的 `platform-run.mjs` 和 `platform-evidence.mjs` 由两个实验共用。新版 08K 入口将两项摘要另存为 `platform-modules.sha256`，保留终端和 `run.log` 原有的摘要清单。历史运行 002、006 没有这个文件。
- 平台以 `--mode=k8s --kube-context=kind-mini-ai-gate --namespace=mini-ai-gate --run-seconds=60 --addr=127.0.0.1:0 --web-dir=web/dist` 启动，另传临时 `--db`。[驱动脚本](../../scripts/kind/dispatch.mjs)用 `POST /api/tasks` 提交名称和申请量，读 `GET /api/tasks/{id}` 与 `GET /api/cluster`，取消用 `POST /api/tasks/{id}/cancel`。每次 HTTP 请求限 5 秒，等待条件、绝对截止时刻、观察和退出结果见 `run.log`。约 6 分钟，成功 Job 的 TTL 等待与其他场景重叠。
- 出现 `Open http://…` 后打开该网址，在 `success` 运行和 `deadline-A` 等待时分别查看任务表，可用浏览器截图保留页面。002、006 使用 Chromium 的截图命令打开该地址，逐张目视核对 `running.png` 和 `pending.png`。截图独立于复跑脚本，离线程序不判断页面，浏览器端到端用例仍只覆盖模拟模式。
- [离线核对](../../scripts/kind/check-dispatch.mjs)读取各步骤的 JSON 响应、`poll.jsonl` 和独立的 `jobs.jsonl`、`pods.jsonl`。后两者从空列表的资源版本开始监听，每条都保留接收时刻和原始对象。按任务 ID 关联 Job 和 Pod，核对身份和 UID。HTTP 观察时刻、平台持久化时间、集群条件时间和监听通知时间各有精度，跨来源的毫秒差不能证明内部事务顺序。
- 成功回写不得早于 Complete 条件的秒级时间，也不得晚于首次解除保护通知的接收时间，后者允许同毫秒。除容器退出时间外，还要先观察到 Pod Succeeded，再观察到 Job Complete。两条监听流同毫秒到达或顺序相反时，记录为证据不足。
- 取消受理后，核对由取消中详情包围的额度样本，并补查同机响应时间明确早于 `endedAt` 的样本。跨越结束时刻或仅凭同毫秒时间无法判断的请求不作判定。删除通知晚于记录的取消时间会提示，晚于首次 HTTP 终态观察则证据不足。重试返回 200 后，至少需要一份新的任务详情来复核归还。

## 额度放行

验收例 2 通过。`nodes.json` 与 `initial.json` 显示两个工作节点 Ready，合格容量分别为 4 和 2，总量 6。依次提交 `four`、`two`、`one`，申请 4、2、1 GPU。前两次返回 RUNNING，第三次返回 QUEUED 和 `INSUFFICIENT_TOTAL`，`totalFree=0`。此时 `full.json` 为已放行 6、剩余 0。先取消排队项，再取消前两项，确认恢复后开始以下实验。

## 派发和成功回写

**待实测项 1 的运行部分（验收例 4）通过。** 2 GPU 任务 `success` 在 23:19:07.838 放行。Job 名称为 `mini-ai-t26ac3c05-1b82-435c-ba4a-0fa544746605-r1`，三个归属标签分别为平台托管者、名称中的任务 UUID 和轮次 1。Job UID 为 `aa29464e-e76b-4ac3-9758-b7011820b248`，Pod 由它控制，在 `mini-ai-gate-worker2` 运行。

`success.observed.json` 的 `execution` 有相同名称、UID、节点、Running 和观测时间 23:19:08.504。历史中 JOB_CREATED 的 `details.jobUid` 与 POD_STARTED 的 `details.nodeName` 均匹配。后者时间为 task 容器的 `startedAt` 23:19:08。按整秒比较，放行不晚于启动，允许同秒。页面 17:19:15（UTC−06:00）显示“已放行”和“Pod Running”。

**待实测项 3（验收例 5）通过。** 容器 23:20:08 正常退出，23:20:10.518 收到 Pod Succeeded，23:20:11.400 收到 Job `Complete=True`，其条件时间为 23:20:11。Pod 终止不晚于该条件。平台 `endedAt` 为 23:20:11.400509790，任务为 COMPLETED，只有一条结束事件，`released={"round":1,"gpus":2}`。`COMPLETED.quota.json` 为占用 0、剩余 6。

**待实测项 2（验收例 5）通过。** 23:20:11.400 的 Complete 通知仍带 `result-sync`，23:20:11.406 收到不带该保护的同一 UID。以 `completionTime=23:20:11` 为起点，TTL 为 300 秒，未观察到提前删除。23:25:11.019 和 23:25:11.026 分别收到 Pod 和 Job 删除通知，后者距完成 **300.026 秒**。`ttl.empty.json` 确认对象均已消失，`success.final.json` 仍只有一次归还。kind 观测与先回写、再移除保护一致。严格顺序由[验收例 18 的故障注入](../../internal/k8s/result_test.go)验证，写结束事件失败时不发 PATCH、保护仍在，重试提交后才移除。

## 等待超时和失败回写

**待实测项 1 的等待部分（验收例 6）通过。** 用[门禁阻塞清单](../../deploy/kind/manifests/gpu-4.yaml)给 Job 和 Pod 增加本轮标识，等 hold 容器在 `mini-ai-gate-worker` 运行。它占满节点的 4 GPU，平台占用仍为 0。提交 4 GPU 的 A，随后提交 3 GPU 的 B。A 的 Job 从 23:20:13 开始计时。A 已获额度，Pod 无绑定节点，`PodScheduled=False`，原因 Unschedulable，消息包含 `2 Insufficient nvidia.com/gpu`。

`deadline-A.observed.json` 为 RUNNING、`podPhase=Pending`、`podNode=null`。17:20:45（UTC−06:00）截图中 A 为“已放行”和“Pod Pending”，B 为“排队”和“总量不足”，剩余额度 2、最大单节点 4。页面没有把 A 显示为运行中。轮询详情共记录 122 次 RUNNING 与 Pending 同时出现。

**待实测项 4（验收例 6）通过。** A 的 Pod 一直未绑定，23:22:13.023 被删除，没有可比较的容器终止时间。Job 于 23:22:13 出现 FailureTarget，23:22:14 才出现 `Failed=True`。从 `status.startTime` 到 A 的 `endedAt`（23:22:14.022657069）共 **121.022657069 秒**（离线脚本按毫秒截断为 121022 ms），落在 120–150 秒内。首次 HTTP 观察到 FAILED 为 23:22:14.769。Job、`execution.failureReason` 与唯一 FAILED 事件的 `details.reason` 都是 `DeadlineExceeded`。归还轮次 1 的 4 GPU，B 的 `admittedAt` 与 A 的 `endedAt` 相同，已放行 3、剩余 3。此时阻塞 Pod 仍在运行。脚本取消 B，保留外部占用，下一项可以在 2 GPU 节点运行。

## 取消

**待实测项 5（验收例 7）通过。** 2 GPU 任务 `cancel` 在 worker2 达到 Pod Running 后，`cancel.before.json` 记录已放行 2、剩余 4。Pod 终止宽限为 5 秒。以下为独立的 HTTP 与监听记录，耗时从首次发送取消请求起算。

| UTC | 观察 |
|---|---|
| 23:22:16.238 → .242 | POST 取消，202、CANCELING、`changed=true`、`endedAt=null` |
| 23:22:16.243 | `cancel.during.json` 仍为已放行 2、剩余 4 |
| 23:22:16.244 | 重试 202、CANCELING、`changed=false`、`endedAt=null` |
| 23:22:16.246 → .254 | Job 已带 `foregroundDeletion`，随后 `result-sync` 消失 |
| 23:22:22.607 | 收到 Pod 删除通知，6.369 秒 |
| 23:22:22.608 → .609 | 最后一条早于结束时间的额度响应仍为已放行 2、剩余 4 |
| 23:22:22.615 | 收到 Job 删除通知，6.377 秒，均在 30 秒内 |
| 23:22:22.620488307 | 平台记录 CANCELED 的 `endedAt` |
| 23:22:22.710 | 首次从详情观察到 CANCELED，6.472 秒 |
| 23:22:22.899 → .900 | 重试 200、`changed=false`，额度恢复为 0、剩余 6 |

`cancel.empty.json` 按托管者和任务 ID 直接列举为空。`CANCELED.json` 只有一个 CANCEL_REQUESTED 和一个结束事件 CANCELED，归还轮次 1 的 2 GPU。重试后，`poll.jsonl` 在 23:25:11.305 发起的详情查询仍只有一次取消请求和一次归还，结束时间、轮次和额度不变。两条删除通知均早于本次平台记录和 HTTP 终态观察。5 秒只涵盖 Pod 的终止宽限，整个取消还需等待级联清理和平台确认。

## 门禁与回归

门禁在同一专用集群上使用独立托管者 `mini-ai-gate`。002 已完成全部任务的额度检查、仅等待成功 Job 的 TTL 时，开始门禁复跑。门禁的容量调整不参与上述任务的放行。按以下顺序另行复跑也可，实测时将编号改为未占用的值。离线命令用对应的已有编号。

```bash
scripts/kind/test-claim.sh 071
scripts/kind/test-watch.sh 072
scripts/kind/test-reconcile.sh 073
node scripts/kind/check-claim.mjs .local/reports/k8s-gate/071
node scripts/kind/check-watch.mjs .local/reports/k8s-gate/072
node scripts/kind/check-reconcile.mjs .local/reports/k8s-gate/073
go test ./internal/k8s ./internal/scheduler -run '^TestDependencyDirection$' -count=1
```

| 门禁条件 | 本轮观察 |
|---|---|
| 3 · 071 | 首次 Created，同名重试 Claimed，UID 都是 `ac5967ee-5004-4ede-b06b-ded401d368e8`。冲突与删除中的对象分别返回 Conflict 和 Terminating，连接超时为 Unknown |
| 4 · 072 | worker2 的可分配量 2 → 3 → 2，观察到 Pod 从 Pending 到 Running、Succeeded，Job 与 Pod 的删除通知和清空快照一致 |
| 5 · 073 | 重启与连接恢复后两次列表版本为 1762 和 1778，分类均为 Mismatch、Missing、Match、Match、Extra。空列表和列举失败各返回四条 Unknown |

**待实测项 6（验收例 15）通过。** 三次门禁实测均退出 0，独立复核和两个依赖方向测试通过。另在 002 中已有托管对象时运行 `scripts/kind/test-dispatch.sh 003`，预检列出两个 Job 和两个 Pod，按预期在启动平台前拒绝。验收例 16 的 `make check`、`make smoke` 和 `make e2e` 通过，默认模式仍为模拟，CI 无需集群。

**中断和清理。** 004 在 Pod Running 时向实验脚本发送 SIGTERM。005 在 A 已 Pending 时向本轮临时平台进程发送 SIGTERM，HTTP 连接中断。两次均按预期退出 1，`cleanup.json` 为空列表，节点校验通过。005 当时按 `targets.json` 中的本轮任务 ID 和阻塞标签清理，删除请求带 UID 前置条件。23:28:50.012 确认阻塞 Job、两个托管 Job 和关联 Pod 均已消失。这项检查只验证实验环境清理，未重启平台。

### 独立审查后的复跑

006 在新建的专用集群复跑。两张截图分别在 17:40:26 和 17:41:25（UTC−06:00）显示 `success` 已放行且 Pod Running、A 已放行且 Pod Pending、B 因总量不足排队。

| 场景 | 006 观察 |
|---|---|
| 成功 | 容器在 23:41:18 退出，23:41:18.812 仍观察到 Pod Running。23:41:19.972 收到 Succeeded，23:41:20.832 收到 Complete，条件时间为 23:41:20。平台记录完成时间为 23:41:20.833014863，23:41:20.838 收到解除保护通知。23:46:20.027 收到 Job 删除通知，距 Job 的 `completionTime` 为 300.027 秒 |
| 失败 | A 在 121.015372857 秒后因 DeadlineExceeded 失败，B 同时放行 |
| 取消 | 23:43:32.910 仍占用 2 GPU。Pod、Job 删除通知分别距请求 6.746、6.754 秒，6.783 秒首次从详情观察到 CANCELED。23:43:33.217 收到重试响应 200、`changed=false`，随后在 .218 收到详情，仍只有一条结束事件，归还第 1 轮的 2 GPU |

006 的 `cleanup.json` 为空列表，节点校验通过，脚本退出 0。002、006 分别通过 9 项重放测试。把 002 中的 Succeeded 通知推迟到 Complete 之后、完成时间和事件一起提前至 23:20:10.600、重试后多记一条结束事件，或把 23:22:22.609 的已放行额度改为 0，原核对器均放过，修复后逐项拒绝。

**提交响应丢失。** 007、008 分别在第 1、2 次 `POST /api/tasks` 收到 201 后，由驱动进程中的故障注入丢弃响应体，等待 1 秒，再在解析任务 ID 前抛错。007 没有 `four.json`，008 有 `four.json` 但没有 `two.json`。两轮按预期退出 1，分别清理了 1、2 个托管 Job。23:46:40.615 和 23:46:54.670 确认无残留，`cleanup.json` 与独立列举均为空，节点校验通过。这里模拟的是平台 HTTP 响应丢失，未模拟集群创建请求超时后的迟到 Job。

**当前清理流程。** 平台停止后，脚本在删除临时数据库前用 Node.js 内置的 `node:sqlite` 只读查询本轮放行任务的 ID 和 Job UID，不依赖提交响应。对托管 Job 核对名称、托管者、任务 ID 和轮次，并比对数据库及首次监听中已知的 UID。阻塞 Job 用创建前保存的 `blocker.input.json` 中的随机标签查找，有创建响应时再核对名称和 UID。已知 UID 不符时跳过该对象并报告失败，其他对象继续清理。没有任何原始 UID 时只能依靠上述归属信息识别，无法区分首次观测前发生的同名同标签替换。PATCH 核验 UID、完整标签和目标保护项，DELETE 带 UID 前置条件。

[清理测试](../../scripts/kind/dispatch-cleanup.test.mjs)使用临时 SQLite 和模拟的 kubectl，不依赖集群。[重放测试](../../scripts/kind/test-dispatch-replay.mjs)只在临时副本中改动通知时间、回写时间、重试后的事件与额度样本。原始记录不变。

复跑结束后，可用 `kubectl --context kind-mini-ai-gate -n mini-ai-gate get jobs,pods` 和 `scripts/kind/verify.sh` 检查清理结果。在专用配置下运行 `scripts/kind/clean.sh` 会删除整个实验集群。

## 证据边界

- [09K 重启对账实测](k8s-reconcile.md)覆盖已记录 UID、停机期间成功结束的情形，以及下述状态注入场景。另见 [RUNNING 期间 Job 被外部删除后取消恢复](k8s-reconcile.md#008-外部删除)。其他崩溃点、创建超时且 Job 在直接列举后才出现、取消与完成竞争均未在集群上复现。
- 071 验证了门禁的认领机制。本轮平台实测走的是新建。平台对未在删除中的同名 Job 的认领见后续[数据库状态注入实测](k8s-reconcile.md#s1-数据库状态注入)和[客户端测试](../../internal/k8s/dispatch_test.go)。
- 未验证真实 GPU 分配、调度器是否按 GPU 打分、SQLite 单连接在并发观测写入下的读延迟或容器内启动 K 模式。
