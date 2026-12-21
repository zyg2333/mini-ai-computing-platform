# Kubernetes 模式的重启对账

[REQ-021](../requirements.md#5-深入方向--optional) 的[重启规格](../../.scratch/k8s-reconcile/spec.md)把“Job 已创建、UID 尚未记录”称为 S1，把“已记录 Job UID，平台停机期间任务结束”称为 S2。这里的 S1、S2 是重启场景编号，与 [Job 金标准](../../internal/jobmanifest/testdata/)的文件名 `S1.yaml`、`S2.yaml` 无关。

本文记录[工单 01](../../.scratch/k8s-reconcile/issues/01-restart-after-completion-during-downtime.md)的验收例 1、2、[工单 02](../../.scratch/k8s-reconcile/issues/02-client-restart-tests-and-manual-recovery.md)的客户端重启测试、[工单 03](../../.scratch/k8s-reconcile/issues/03-claim-after-state-injection.md)的验收例 9 和[工单 04](../../.scratch/k8s-reconcile/issues/04-external-deletion-on-kind.md)的验收例 10。

08K 指此前的[派发、回写与取消阶段](k8s-dispatch.md)，09K 指本次重启对账阶段。001–009 是本阶段的运行编号，对应本地 `.local/reports/k8s-reconcile/<运行编号>/`。下文时间均为 UTC。

## 复跑

在仓库根目录用 Bash 执行。按 [README 的本机 Kubernetes 模式](../../README.md#本机-kubernetes-模式)准备本地镜像、专用 kind 集群和独立的 `KUBECONFIG`，执行到 `scripts/kind/verify.sh`。不要同时运行其他平台或派发实验。重启实验约需 7–8 分钟。先用 Node.js 内置的 `node:sqlite` 在停机时注入 S1 状态，等 C 完成后再运行 S2。取消 B 并确认额度归零后，在同一平台进程上运行外部删除段。客户端测试可单独执行，无需集群。

```bash
go test -race ./internal/k8s -count=1 -run '^TestObserver(Restart.*|RecoversResultAfterDowntime|PatchesOnlyAfterCompletionCommits)$'
go test -race ./internal/k8s ./internal/service -count=1 -run '^Test(CancellationRequiresEmptyDirectListsBeforeReleasingQuota|CancellationAndJobResultHonorFirstDecision)$'
node --test scripts/kind/platform-run.test.mjs

run=$(date +%Y%m%d%H%M%S)
scripts/kind/test-restart.sh "$run"
report=".local/reports/k8s-reconcile/$run"
node scripts/kind/check-restart.mjs "$report"
node scripts/kind/test-restart-replay.mjs "$report"
```

- [入口](../../scripts/kind/test-restart.sh)要求未用过的至少三位数字。前后均核对节点，启动前在专用命名空间的所有可列举资源中查找平台托管者标签。002 在 001 的停机期间试跑预检，发现 A 的 Job 和 Pod，按预期退出 1，未启动平台或清理 001 的对象。两位编号和重复编号均被拒绝。
- 001–009 使用 Linux amd64、kind v0.33.0、Kubernetes v1.37.0、kubectl v1.37.4、Node.js v24.14.1 和 Go 1.27.5。控制面节点不计入额度。两个 Ready 的合格工作节点分别登记 4 和 2 个模拟 GPU。镜像与导入方式见[可行性验证](k8s-gate.md#镜像导入)，不涉及真实设备。
- [驱动](../../scripts/kind/restart.mjs)在三段中均使用同一二进制、同一临时 SQLite 文件和同一组参数，包括 `--mode=k8s --kube-context=kind-mini-ai-gate --namespace=mini-ai-gate --run-seconds=60 --addr=127.0.0.1:0`。无需手动触发对账。首次成功读取 `GET /api/cluster` 记为 HTTP 就绪。worker 可以更早开始，因此用调用 `spawn` 之前的时刻计算 S2 重启后的 30 秒期限。分别核对首次从 HTTP 观察到已完成和收到 Job DELETED 的时间。若平台的 `endedAt` 与拉起进程或收到删除通知落在同一毫秒，驱动的时间精度不足以分辨先后，判为证据不足。
- `run.log` 记录版本、文件摘要、观察条件、绝对截止时刻和退出结果。`initial.json`、`stopped.json`、`restart.json` 记录 S2 进程与时刻。HTTP 单次请求限 5 秒，分步响应和轮询分别见各 JSON 文件和 `poll.jsonl`。S2 平台日志为 `initial.log` 和 `restart.log`。S1 对应文件均带 `C.` 前缀。外部删除段的独立快照带 `D.` 前缀。
- 独立的 Job、Pod 监听分别从提交前空列表的资源版本开始，原始通知和接收时间在 `jobs.jsonl`、`pods.jsonl`。三段共用这两条连接，分别设 1200 秒超时，覆盖等待完成、TTL、重启清理和外部删除。提前断开或收到错误就让本轮失败。停机期间的判断只使用这两条流。A 的 Job 完成后最多等 400 秒。
- 平台退出后按 [08K 的清理流程](k8s-dispatch.md#独立审查后的复跑)比对数据库及监听已知的 UID，删除临时凭据、二进制和数据库。入口成功前自动执行[离线核对](../../scripts/kind/check-restart.mjs)。[反例重放](../../scripts/kind/test-restart-replay.mjs)只修改临时副本。复跑结束后可用 `kubectl --context kind-mini-ai-gate -n mini-ai-gate get jobs,pods` 复查。专用集群不再需要时，可在同一配置下执行 `scripts/kind/clean.sh` 删除整个实验集群。

## 客户端重启测试

[Observer 测试](../../internal/k8s/restart_test.go)停止旧观测者，在同一 SQLite 文件上重建服务和 Observer，使用新的 fake clientset 表示停机后的集群。每组都通过[额度检查](../../internal/service/servicetest/invariants.go)，按 RUNNING 和取消中任务的申请量独立核对已放行额度，核对终态任务唯一的结束事件、轮次和归还量。以下用例均通过。

| 验收例 | 测试 | 中断位置和重启后的观察 |
|---|---|---|
| 12 | `TestObserverRestartBeforeCreate` | 放行后尚未创建，集群为空。启动扫描触发一次创建，记录 UID 和一条 JOB_CREATED，额度不变。 |
| 用户故事 9 | `TestObserverRestartClaimsExistingJob` | 创建后尚未记录 UID。同名 Job 归属吻合且未在删除中，平台记录原 UID 和一条 JOB_CREATED，没有创建请求。 |
| 1 | `TestObserverRecoversResultAfterDowntime` | 已记录 UID，停机期间成功或因截止时间失败。先提交结果和排队任务的放行，再移除保护，详见下文。 |
| 3 | `TestObserverRestartAfterResultCommit` | 已完成，尚未移除保护。无论是否已有删除时间戳，首次列举都触发一次校验 UID、归属标签和保护项位置的 PATCH。任务、事件和额度不变。 |
| 4 | `TestObserverRestartRepeatedCompletion` | 首次处理完成结果后只归还一次，排队任务只放行一次。随后分别入队并等待三轮，SQLite 触发器拒绝目标任务行及事件表的增删改，未触发写入错误。各轮快照不变，全程一次 PATCH。 |
| 5 | `TestObserverRestartDuringCancellation` | 取消中重启。即使 Job 已成功，仍以原 UID 为前置条件删除，再移除保护。只剩 Pod 时仍保留额度。若重启时两者已消失，启动扫描直接完成取消。 |
| 6 | `TestObserverRestartAfterExternalDeletion` | 已记录 UID，Job 消失或正在删除且没有终态条件。经过一次周期扫描仍为 RUNNING。HTTP 取消返回 202，残留 Job 先删除再解除保护。最终已取消，全程没有创建请求。 |
| 7、8 | `TestObserverRestartUnclaimedDeletingJob` | 未记录 UID，同名 Job 已在删除中且带成功条件。平台拒绝认领并退避重试。先取消再移除对象，任务最终已取消。先移除对象则创建新 UID 的 Job，额度不变，没有结束事件。 |

测试用虚拟时间区分启动入队、退避和 60 秒周期扫描。例 3–6 在平台发出 PATCH 后按原名读回 Job，确认 UID 不变且只剩其他控制器的保护项。例 5–7 在直接列举 Job、Pod 时检查任务仍为取消中，列举为空后才观察到已取消。

例 7 在首次拒绝后推进 250 毫秒，期间没有新通知或手动入队，再次看到拒绝日志。收到取消后又观察到一次拒绝，此时仍无 UID 或 JOB_CREATED，也没有创建、删除或 PATCH 请求。fake clientset 不模拟垃圾回收和 finalizer，测试直接从对象跟踪器中移除对象，只验证[人工恢复顺序](../../README.md#人工恢复)，未实测人工 PATCH 命令。

**验收例 1 的事务边界。** 先让 2 GPU 的 A 记录 Job UID，4 GPU 的 B 因总量不足排队。新 fake clientset 只有节点和同 UID 的 Job。Job 带删除时间戳和删除保护，没有 Pod。分别给定 `Complete=True` 和 `Failed=True`，后者保留 `DeadlineExceeded`。

在写 B 的放行事件时注入 SQLite 故障，两组中 A 的结果和 B 的放行都回滚，集群只收到列举和监听请求。自动重试后，A 只有一条结束事件，归还第 1 轮的 2 GPU，B 在相同时间放行一次。fake 收到 PATCH 时，从服务已经可以读到 A 的终态和 B 的 RUNNING。两组都只收到一次移除删除保护的 PATCH，核对了 UID、归属标签和保护项。故障前后及重试后均以任务状态和事件独立核对额度。

## 中断清理

003 用于检查实验中断后的清理。入口记录 `stopped.json` 后向入口脚本发送 SIGTERM。此时旧平台已退出，A 的 Job 仍在运行。清理程序按 UID `83a1ad5f-e03f-4f41-b42a-f76906aaf478` 处理，01:11:03.961 确认没有托管 Job 和 Pod。脚本按预期退出 1，节点校验通过，随后独立列举命名空间也为空。002 和 003 都不作为重启成功的证据。

## 001 时间线

2026-12-21。A 的 Job UID 为 `cc4cb228-4940-4351-bc22-84beb430656a`。A 和 B 各申请 4 GPU。

| UTC | 观察 |
|---|---|
| 01:03:16.612 → .615 | A 返回 RUNNING，B 返回 QUEUED，原因为 `INSUFFICIENT_TOTAL`，剩余额度 2 |
| 01:03:17.321 → .529 | 独立监听看到 A 的 Pod Running，HTTP 详情确认 UID 和节点 `mini-ai-gate-worker`，已放行 4、剩余 2 |
| 01:03:17.530 → .532 | 发出 SIGKILL，确认旧进程因该信号退出，以 .532 为停机时刻 |
| 01:04:17 | A 的 task 容器 `finishedAt`，退出码 0 |
| 01:04:20 | Job 的 `Complete=True` 条件时间和 `completionTime`，01:04:20.225 收到通知 |
| 01:09:20.014 | 收到删除时间戳为 01:09:20 的 Job，仍带 `result-sync` 和 `foregroundDeletion` |
| 01:09:20.024 → .030 | 收到 Pod 删除通知，随后 Job 只剩 `mini-ai-platform.io/result-sync`，仍有 `Complete=True` |
| 01:09:20.240 | 在原数据库上拉起新进程，距完成 300.240 秒 |
| 01:09:20.363002603 | A 的 `endedAt` 和 B 的 `admittedAt` |
| 01:09:20.371 | 收到 A 原 UID 的 Job DELETED，旧对象仍列有 `result-sync` |
| 01:09:20.398 → .400 | HTTP 就绪，已放行 4、剩余 2。首次从详情观察到 A 已完成 |
| 01:09:20.401 → .552 | 直接按 A 的任务 ID 列举 Job 和 Pod，均为空 |
| 01:09:20.554 → .558 | B 为 RUNNING，Pod Pending，已放行 4、剩余 2。取消返回 202 |
| 01:09:21.750 → .755 | 收到 B 的 Pod 和 Job 删除通知 |
| 01:09:21.760460915 → .878 | B 记为已取消，直接列举为空，已放行 0、剩余 6 |

## 004 审查修复后复跑

2026-12-21 用同一专用集群和新数据库复跑。A 的 Job UID 为 `0b6ce2ef-36f5-4ff2-b4cd-461e1f70482b`。01:14:10.698 确认停机，容器于 01:15:10 正常退出，Job 于 01:15:13 完成。删除时间戳为 01:20:13，01:20:13.017 收到 Pod 删除通知，.024 时 Job 只剩 `result-sync`。

01:20:13.114 拉起新进程，.232153227 记为 A 完成和 B 放行的共同时间，.240 收到同 UID 的 Job DELETED，.271 HTTP 就绪，.272 读到 A 已完成。B 于 01:20:14.869028276 记为已取消。A 和 B 的直接列举均为空，已放行额度恢复为 0。004 的 `run.log` 中 11 个脚本的文件摘要与复跑版本一致。

本轮驱动分别等待已完成和 Job DELETED，两者共用从拉起进程算起的 30 秒期限，删除通知按接收时刻判定。001、004 当时各通过 23 项离线重放，包括原始记录和 22 个反例。反例涉及停机同秒、时间倒序、提前删除、剩余保护项、UID 替换、超时、重复事件和额度样本与任务状态矛盾等情形。

## 005 独立审查后复跑

2026-12-21 在新建的专用集群复跑。A 的 Job UID 为 `bbfc87f2-ff86-47c2-b7b5-1d780dff96ff`。01:35:29.213 确认停机，容器于 01:36:29 退出，Job 于 01:36:31 完成。01:41:31.008 首次收到删除标记，距完成 300.008 秒。删除时间戳为 01:41:31，.018 收到 Pod 删除通知，.023 只剩 `result-sync`。

01:41:31.033 重启，.149557403 记录 A 完成和 B 放行，.156 收到同 UID 的 Job DELETED，.188 HTTP 就绪，.190 首次读到 A 已完成。两次观察距重启分别为 123 和 157 毫秒。B 于 01:41:32.389756171 记为已取消，已放行额度归零。独立列举无残留，`run.log` 的 11 个脚本摘要与本轮版本一致。

- 001、004、005 各通过 32 项离线重放。三轮重启后首次轮询都读到已完成。临时副本另测先读到 RUNNING 的情形，核对每份详情的任务 ID、原 UID、唯一创建事件和 4 GPU 申请量。监听收到删除标记或平台重启早于 `completionTime` 加 300 秒，均视为证据不足。
- HTTP 与 DELETED 的期限均按记录的接收时刻判定。[轮询测试](../../scripts/kind/platform-run.test.mjs)模拟写入耗时 5 毫秒，29.996 秒和 30.000 秒收到完成响应均通过，30.001 秒收到则超时。

## S1 数据库状态注入

006，2026-12-21。**用数据库状态注入模拟创建与回写之间的中断**。实际发出 SIGKILL 时，平台已经记录了 UID 和 Pod 运行事件。实验只改本轮临时数据库，未在创建与回写之间的真实窗口停机。

C 申请 2 GPU，任务 ID 为 `377a2b96-2b37-402b-ab14-6351a572d3cb`。Job 名称为 `mini-ai-t377a2b96-2b37-402b-ab14-6351a572d3cb-r1`，原 UID 为 `ad230dfc-0d90-46fb-89b4-e80ae9514338`。

| UTC | 观察与原始证据 |
|---|---|
| 02:08:42.834 | 独立监听收到该名称的 ADDED，记录原 UID（`jobs.jsonl`） |
| 02:08:43.528 → .749 | `pods.jsonl` 看到原 Job 的 Pod Running，`C.running.json` 确认平台已记录原 UID。向平台发送 SIGKILL，.749 确认退出 |
| 02:08:43.751 → .754 | `C.original.json` 保留停机后的任务行和四条事件。一个事务内更新任务行，分别删除 JOB_CREATED 和 POD_STARTED，三条语句各影响 1 行。`C.injected.json` 中 C 仍为 RUNNING，`job_uid`、`pod_phase`、`pod_node`、`observed_at` 均为 SQL NULL，只剩原来的 SUBMITTED 和 ADMITTED |
| 02:08:43.763 → .925 | 在原数据库上拉起新进程，.879786761 记录一条新的 JOB_CREATED，.919 HTTP 就绪，已放行 2。`C.claimed.json` 中 C 为 RUNNING，`execution.jobUid` 与唯一 JOB_CREATED 的 `details.jobUid` 都等于原 UID |
| 02:08:43.925 → 02:08:44.029 | 收到详情后立即按原名执行 `kubectl get job`。`C.job.json` 中 UID 相同，`active=1`，未在删除中，没有终态条件 |
| 02:09:46.631 → .748 | 独立监听收到 Complete=True。C 的 `endedAt` 为 02:09:46.631426265，`C.completed.json` 只有一条带原 UID 的 JOB_CREATED 和一条 COMPLETED，`details.released` 为 `{"round":1,"gpus":2}`。已放行额度归零 |
| 02:09:46.752 | C 所在的平台进程正常退出，启动 S2 的初始进程 |

离线核对逐行比较注入前后任务和事件。影响行数或注入状态不符时本轮无效。驱动将断言失败时的事务内快照和影响行数另存为 `C.injection-failed.json`，标记 `committed: false`，回滚后退出。只有提交成功才写 `C.injected.json`。Job 终态条件只增不减，因此直接查询仍无终态条件，证明此前读取详情时 Job 尚未结束。若重启时已观测到终态，或紧接详情的查询已有 `Complete=True` 或 `Failed=True`，本轮证据不足。UID 替换、同名 ADDED 多次、创建或结束事件重复均判失败。

## 006 同轮的 S2 复核

A 的 Job UID 为 `ce5dabdd-39f5-4566-8111-fd1d457434dd`。02:09:47.827 确认停机，容器于 02:10:48 退出，Job 于 02:10:50 完成。02:15:54 出现删除标记，.643 收到 Pod 删除通知，.647 只剩 `result-sync`。平台于 .669 重启，.797792684 回写 A 已完成并放行 B 一次，.807 收到 A 的 Job DELETED，.877 HTTP 就绪。B 于 02:16:01.026634373 记为已取消。直接列举无残留，已放行额度归零。

006 退出 0，前后节点校验均通过。实测时核对了 `run.log` 中的 11 个脚本摘要。006 当时通过 57 项重放，包含原始证据、25 个 S1 反例和 31 个 S2 回归场景。001、004、005 仍各通过 32 项重放。

## 007 审查修复后复跑

2026-12-21，沿用专用集群，使用新数据库。02:19:06.778 确认平台退出，三条注入语句各影响 1 行，.785 重启，.901482774 记录原 UID `928a4b50-73e9-4693-b55e-18573fcb26c1`。.944 读到 C 为 RUNNING，.945 发起直接查询，02:19:07.073 确认同一 Job 尚无终态条件。独立监听中同名 ADDED 只有一次。02:20:09.788814382 记录 C 完成，归还第 1 轮的 2 GPU，已放行额度归零。

02:20:11.168 再次确认停机。A 的 Job 于 02:21:15 完成，02:26:20.494 只剩平台的保护项。平台于 .751 重启，.86935976 记录 A 完成和 B 放行，.877 收到 A 原 UID 的 DELETED，距重启 126 毫秒。B 于 02:26:23.116584172 记为已取消，已放行额度归零。独立列举确认没有残留，节点校验通过，007 退出 0，11 个脚本摘要与修复后的文件一致。

006、007 当时各通过 62 项重放。新增的 5 个反例覆盖整组 C 快照丢失、详情请求路径错误、直接查询的命名空间错误、通知迟到但终态条件时间早于重启，以及平台提前记录完成。核对器结合共享轮询和监听识别 C，避免把缺失快照的报告当作只有 S2 的历史记录。A 仍按原有条件等待 Pod Running，只有 C 在注入前额外等待 POD_STARTED。

独立审查后，使用原始 006、007 各通过 71 项离线重放。新增检查涵盖监听与直查中的归属标签、首次带 UID 轮询的创建事件及响应时间。创建与重启同毫秒、结束与最后一次 RUNNING 请求开始同毫秒均判为证据不足。直接查询读到非终态后，Job 可能在响应返回前结束，允许首次后续轮询就读到已完成。此次复核未重新采集集群记录。

## 008 外部删除

D 申请 2 GPU。驱动等待平台记录 UID、独立监听看到 Pod Running，再直接列举，核对 Job 的名称、UID、三个归属标签、`result-sync` 和正在运行的容器。随后执行 `kubectl delete job <名称> --cascade=background --wait=false`。默认等待会阻塞到平台移除删除保护。

看到删除标记后，若 Pod 仍在运行且 Job 没有终态条件，驱动观察到删除命令返回约 5 秒后再直接列举。若 Pod 停止运行、Job 出现终态条件或消失，则提前取样。等待上限为 15 秒。记录集群状态、额度和任务详情后才调用平台取消。取消返回 202 后最多等 30 秒，从 HTTP 首次读到 CANCELED 就立即列举 Job 和 Pod。

### 观察与判定

2026-12-21，**命中人工恢复分支**。任务 ID 为 `c9dbaa15-aa84-43fe-97b1-95910042fecc`，Job UID 为 `f7d6882d-0c9f-4dd5-a478-3ebc02048ceb`。下表文件均在 `.local/reports/k8s-reconcile/008/`。

| UTC | 观察与原始证据 |
|---|---|
| 02:51:15.549 → 02:51:16.553 | `jobs.jsonl` 中该名称唯一的 ADDED。平台已记录同一 UID。`D.before.json` 中 Job 受保护且未在删除中，Pod 的 task 容器正在运行。已放行 2、剩余 4。 |
| 02:51:16.554 → .774 | `D.delete.json` 记录后台级联删除命令和输出。独立监听收到带删除时间戳的 Job，仍有 `result-sync`。 |
| 02:51:21.878 → .989 | `D.observed.json` 中原 Pod 仍在运行，Job 仍有删除保护，没有 Complete=True 或 Failed=True。`D.observed.quota.json` 和 `D.observed.task.json` 显示仍占 2 GPU、状态 RUNNING。 |
| 02:51:21.989 → .995 | `D.cancel.json` 中取消返回 202，状态 CANCELING。`D.cancel.quota.json` 中已放行额度仍为 2。 |
| 02:51:28.941 → .949 | `pods.jsonl`、`jobs.jsonl` 依次收到原 Pod、Job 的 DELETED。 |
| 02:51:28.954846308 → 02:51:29.145 | 平台记录 `endedAt`。`poll.jsonl` 在 02:51:29.035 首次读到 CANCELED，随后 `D.empty.json` 直查为空。`D.final.json` 只有一条 JOB_CREATED、一条 CANCEL_REQUESTED 和一条 CANCELED，`released` 为 `{"round":1,"gpus":2}`。`D.final.quota.json` 中已放行 0、剩余 6。 |

同轮 S1 的三条语句各影响 1 行，C 在 Job 结束前认领原 UID，02:45:03.098789274 记为已完成。S2 在 02:45:04.541 确认停机，A 于 02:46:08 完成，02:51:13.373 只剩平台保护。02:51:13.644 重启，128 毫秒后收到原 Job 的 DELETED。B 只放行一次，取消后额度归零。三段从首次启动到结束监听约 451 秒，未达到 1200 秒上限。008 退出 0，清理后无残留，节点校验通过，11 个脚本摘要与采集版本一致。

### 分支与证据层级

- 以平台先提交的决定为准。没有结果时，删除本身不能改变 RUNNING 或归还额度。取消先提交时，即使随后观察到 Job 已结束，也只能收敛到 CANCELED。成功或失败先提交时，结束事件须与 Job 条件相符，取消返回 409，此轮未覆盖人工恢复。所有分支均检查原 UID、同名 Job 只有一次 ADDED、唯一的创建和结束事件、第 1 轮归还 2 GPU 及额度汇总。
- kind 核对可观察的先后。已取消后直查仍有对象判失败。首次 HTTP 已取消响应早于任一删除通知的接收时刻，判证据不足。通知可能迟到，`endedAt` 与通知的时间差只提示，不用于判定内部事务顺序。
- 平台内部的直接列举由 08K 验收例 24 的 [TestCancellationRequiresEmptyDirectListsBeforeReleasingQuota](../../internal/k8s/cancellation_test.go) 验证。即使缓存为空，直接列举发现 Job 或 Pod、任一列举出错时都保持取消中并保留额度，两者均为空才归还。[TestObserverRestartAfterExternalDeletion](../../internal/k8s/restart_test.go) 另覆盖重启后 Job 已消失或仍在删除且没有终态条件的恢复过程。

## 009 外部删除审查后复跑

2026-12-21，在同一专用集群用新数据库复跑。修复后的驱动分别记录 Pod 是否正在删除和 task 容器是否仍在运行。008 的原始监听中，取消后版本 1877、1879 的 Pod 已带删除时间戳，容器仍在运行，到版本 1890 才观测到终止。该变化发生在取消请求之后，未影响 008 取消前的判断。

- S1 在 Job 结束前认领原 UID。S2 在 03:03:13.212 重启，125 毫秒后收到原 Job 的 DELETED，B 只放行一次。03:03:14.765161901 记录 B 已取消。
- D 的 Job UID 为 `24e6f666-7b74-4939-870e-483bcb5d641b`。03:03:16.409 外部删除命令返回。03:03:21.627 观察到 Job 正在删除、无终态条件，Pod 未在删除且容器仍在运行。D 为 RUNNING，已放行 2 GPU。03:03:21.634 取消返回 202，取消中仍占 2 GPU。
- 03:03:27.773 收到 Pod DELETED，.779 收到 Job DELETED。平台记录的 `endedAt` 为 03:03:27.784476981。03:03:27.989 首次从 HTTP 读到 CANCELED，03:03:28.090 直查确认清空。只有一次同名 ADDED 和一条 CANCELED，归还第 1 轮的 2 GPU，已放行额度归零。009 退出 0，11 个脚本摘要均与修复版本一致。

008 和 009 采集时各通过 105 项离线重放，包括旧有 71 项。新增用例覆盖终态与 409、取消与结果竞争、清空和归还顺序、通知迟到、过时快照及任务身份不符。001、004、005 各通过 32 项，006、007 各通过 71 项。重放只改动临时副本。两轮结束后均独立复查命名空间没有 Job 或 Pod。

独立审查后，用原始 008、009 各通过 117 项重放。新增检查核对放行轮次和额度、任务身份、观测时间与失败原因。若原容器的结束时间明确早于删除请求，本轮缺少运行中删除的证据。若直接查询同一 Job 时仍无终态条件，平台记录的结果不得早于该次查询开始，允许在查询期间结束。驱动的 30 秒期限按两条删除通知中较晚的接收时刻判断。[驱动测试](../../scripts/kind/platform-run.test.mjs)覆盖直查跨过期限以及任一通知晚到的情形。此次未重新采集集群记录。

## 判定与证据边界

验收例 2 通过，001、004、005、006、007、008 和 009 均退出 0。`cleanup.json` 中没有残留对象，前后节点校验均通过。第 1–3 项的耗时取自 001。

1. **删除保护挡住 TTL 删除，通过。** 容器退出和 Job 完成均晚于停机时刻，任一与停机同秒都视为证据不足。Job 的 `ttlSecondsAfterFinished=300`，删除时间戳恰为 `completionTime` 加 300 秒。重启前所有关联 Pod 均已删除，`protected.json` 与监听中最后一条重启前通知一致，只有平台的保护项，且停机期间没有 Job DELETED。
2. **回写和删除的观察顺序，通过。** 从拉起进程算起，约 123 毫秒记录结果，131 毫秒收到删除通知，160 毫秒从 HTTP 读到已完成，均在 30 秒内。`A.empty.json` 确认清空。没有单独的解除保护通知。通知时间只表明观察与预期顺序一致。严格的先提交、再 PATCH 由[验收例 1](#客户端重启测试)和 [08K 的故障注入测试](../../internal/k8s/result_test.go)验证，后者在写结束事件时制造失败并检查保护仍在。
3. **额度只归还一次且可再用，通过。** A 的 `completed.json` 与清理 B 后的 `final.json` 都只有一条 JOB_CREATED 和一条 COMPLETED，`details.released` 为 `{"round":1,"gpus":4}`。B 的 `promoted.json` 和 `canceled.json` 均只有一次 ADMITTED，时间与 A 结束完全相同。初始、停机前、重启就绪、确认 B 放行、取消清理后，已放行额度依次为 0、4、4、4、0，与各时刻 RUNNING 和取消中任务的申请量之和一致。
4. **同名认领，通过（验收例 9）。** [006 和 007 的数据库状态注入](#s1-数据库状态注入)后，平台在 Job 结束前记录原 UID。独立监听中该名称只有一次 ADDED，C 最终完成，只归还一次 2 GPU。
5. **外部删除后取消恢复，通过（验收例 10）。** [008](#008-外部删除) 和 [009](#009-外部删除审查后复跑) 在观察窗口内未见 Job 终态条件，Pod 仍在运行。取消前保留额度，取消后没有重派，只归还一次。结果先提交并返回 409、Job 已有终态条件但平台先提交取消的情形只做了离线重放，未在本轮集群复现。

[REQ-021](../requirements.md#5-深入方向--optional) 已完成，[有已知限制](../../README.md#kubernetes-执行模式的限制)。A 的 Pod 在停机期间已被清理，重启后的详情仍显示停机前最后观察到的 Running，任务状态已是 COMPLETED。停机期间失败、其他崩溃点和 S1′（未记录 UID 且已在删除中的同名 Job）的恢复顺序只有[客户端测试](#客户端重启测试)。[人工 PATCH 命令](../../README.md#人工恢复)未在集群实测。取消与完成竞争由[单进程 SQLite 并发测试](../../internal/service/quota_cancellation_test.go)验证。
