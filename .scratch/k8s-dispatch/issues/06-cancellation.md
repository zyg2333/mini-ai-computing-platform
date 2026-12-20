# 06: 取消

**What to build:** 用户取消排队中的任务时，立即得到 200 和已取消。取消已放行的任务时，得到 202 和**取消中**，页面显示“取消中”并禁用“取消”按钮，任务仍占着**额度**。平台随后删除 Job：用 Foreground 方式，删除请求带 UID 前置条件，再移除删除保护；然后绕过缓存直接列举，确认 Job 和 Pod 都已消失、本进程也没有未返回的创建请求，才把任务记为已取消并归还额度。重复取消返回 202 或 200，不会出错。取消与创建、取消与终态回写竞争时，结局都由先提交的决定确定，额度只归还一次。已取消的任务若又出现身份相符的 Job，会被删除。

**Blocked by:** 05

**Status:** resolved

规格：`.scratch/k8s-dispatch/spec.md`（状态与转换中的取消各行和 CANCELED 的迟到 Job；取消；派发与认领中回报 UID 时任务已取消中或已取消的处理；API 契约中的取消；控制台中的“取消中”和“取消”按钮；验收例 8、9、10、19、23、24，21 中误删除的部分，14 的取消中部分，16；用户故事 39–51、56）

- [x] 取消 QUEUED 任务沿用现有写入顺序，返回 200；取消 RUNNING 任务时，在锁内写入 CANCELING 和“取消请求”事件，保留额度，返回 202，提交后入队；CANCELING 时再取消返回 202 且 `changed=false`；CANCELED 时再取消返回 200 且 `changed=false`；COMPLETED 或 FAILED 时返回 409 `STATE_CONFLICT`
- [x] 取消中的处理：缓存中仍有 Job 时，先核对名称、三个归属标签和已记录的 UID（尚未记录 UID 时先认领），再以 Foreground 方式删除，删除请求带 `preconditions.uid`，然后移除删除保护；同名对象身份不符或 UID 不同时不删除，记日志后重试；遇到 404 按成功处理
- [x] 缓存中已经没有 Job 和 Pod 时，返回“直接列举”动作，按任务 ID 和托管者标签直接 List Job 和 Pod；两者都为空，并且没有未返回的创建请求时，在锁内确认仍是 CANCELING，再写入 CANCELED 和结束事件、归还额度并重新调度。列举仍有对象时回到删除；列举出错时不认为对象已消失，退避重试
- [x] 进入 CANCELING 后，观测到的 Job 成功或失败都不改变结局
- [x] 回报 UID 时，任务为 CANCELING：记录 UID 并返回删除动作；任务为 CANCELED：以该 UID 为前置条件删除迟到的 Job 并移除删除保护，记录日志，不动额度。任务已是 CANCELED、informer 才首次观测到身份相符的 Job 时，做同样的处理
- [x] API：新增“取消请求”事件；已放行任务的 CANCELED 结束事件按 K 模式形态记录执行轮次和归还的额度，从排队中取消时 `released` 仍为 null。取消接口按结果返回 200 或 202，202 时任务的 `endedAt` 为 null，处理函数不得假设结束时间存在；契约和路由测试同步
- [x] 控制台：CANCELING 显示为“取消中”，“取消”按钮禁用；取消得到 202 时提示“已接受取消，正在清理集群对象”，得到 200 时沿用现有提示
- [x] 测试：
  - 验收例 8（fake clientset + 真实 SQLite）：worker 已决定创建、创建前提交了取消
  - 验收例 9：CANCELING 时观测到 Job `Complete`
  - 验收例 10：预先写入 CANCELING 后并发回写失败和完成取消，最终为 CANCELED
  - 验收例 19（HTTP）：CANCELING 时 fake 集群不执行删除，重复取消返回 202
  - 验收例 21 的误删除部分：同名对象被替换为身份不符的 Job B 时，不删除 B
  - 验收例 23（真实 SQLite 并发）：从 RUNNING 开始，取消与终态回写按先提交的决定分三种情况
  - 验收例 24：直接列举的四种结果
  - 取消先提交、worker 之后才处理该任务：不返回创建动作，直接进入删除或直接列举，不产生 Job
  - 已取消任务被 informer 首次观测到迟到的身份相符 Job：以其 UID 为前置条件删除，不动额度
  - HTTP 契约：首次取消 QUEUED 为 200、`changed=true`、`released` 为 null；首次取消 RUNNING 为 202、`changed=true`、`endedAt` 为 null；重复取消 CANCELING 为 202、`changed=false`；完成取消后再取消为 200、`changed=false`，结束事件记录执行轮次和额度
  - 组件测试：“取消中”的显示、按钮禁用和两种提示
- [x] 开发者用预览开关在 kind 上自测一次取消（相当于验收例 7），使用独立的临时数据库，结束时确认没有残留的平台 Job 和 Pod，命令和观察记在 Comments（不作为正式证据）
- [x] `make check`、`make smoke`、`make e2e` 通过；README 中 K 模式的状态按功能语言更新
- [x] 审查发现按 `agent-prompts.md` 第 6 节追加到本票 Comments，逐条写明实现者和发现者（A、B、C）

## Comments

- 来自 01：068 说明 Pod 进入终态后 GPU 即可被重新调度。取消仍要在缓存清空后按任务 ID 和托管者直接列举 Job 与 Pod，二者均为空且无未返回的创建请求，才可在锁内复核状态并完成取消。门禁 `Reconcile` 将空列表归为 Unknown，仅用于只读分类。
- 来自 03：`service.endTask` 当前只允许 K 模式排队任务同步取消，RUNNING 由转换表拒绝直接转 CANCELED，CANCELING 有临时冲突分支。接入异步取消时替换这两处处理，保留额度直到确认清理完成。`httpapi.changeTask` 目前解引用 `EndedAt`，202 必须允许为空。排队取消仍为 200、`released` 为 null，清理完成后用 `TaskQuota` 归还。控制台补齐取消中按钮及 202 反馈。修改终态读取后核对 `scripts/task-reliability/` 中各补丁仍可应用。
- 来自 04：创建或直接读取后的第二次 `SyncTask` 当前只检查错误。接入取消时还要执行它返回的删除动作。CANCELING 已可记录迟到的 UID，CANCELED 目前会提前返回，需补齐迟到 Job 清理。取消意图提交后可用 `Tx.AfterCommit` 通知队列，回调仅入队。取消确认仍需绕过缓存直接列举。HTTP 入口现为 `handler.changeTask`，返回 202 时避免解引用空的 `EndedAt`。
- 来自 05：`SyncTask` 已处理缓存观测和创建回报的 `RemoveProtection`，两条路径都在 `Observer.syncTask` 执行锁外动作。请在同一出口接入取消删除，先带 UID 前置条件 Foreground 删除，再用 `removeProtection` 做带校验的 JSON Patch。Job 名称只用于定位任务，仍须核对三个归属标签与已记录 UID。保留终态迟到 Pod 的补录，在 CANCELED 分支接入迟到 Job 清理。`RecordJobResult` 只处理 RUNNING 的成功和失败，取消须在确认集群清空后从 CANCELING 结束，事件复用 `round`、`gpus`，排队取消继续为 null。将 `TestKubernetesCompleteRejectsEveryExistingStatusBeforeConflicts` 中临时写入的 CANCELING 改为真实取消请求。

### 验证结果

- `make check`、`make smoke`、`make e2e` 在实现和修复后各通过一次。前端 112 个测试、脚本 24 个测试、模拟模式 Chromium 端到端用例通过。未设置预览开关仍拒绝启动 K 模式。
- `go test -race ./internal/k8s ./internal/service ./internal/httpapi -run 'Cancellation|CanceledTask|DirectListDelete|TestActiveTaskScan|TestTerminalJobObservation|TestQuotaDropAndRecovery|KubernetesCompleteRejects' -count=10` 通过。真实 SQLite 验证三种先提交的决定、失败与取消确认并发、后继放行失败回滚和迟到 Pod 补录。fake clientset 覆盖创建未返回、删除顺序与前置条件、残留对象、直接列举错误、重复取消和迟到 Job。四个 `scripts/task-reliability/*.patch` 均通过 `git apply --check`。
- 取消请求事件名为 `CANCEL_REQUESTED`，`details` 为空对象。已放行任务在唯一的 `CANCELED` 事件归还本轮额度。排队取消没有请求事件，`released` 为 null。

### kind 开发自测（验收例 7，不作为正式证据）

2026-12-20，以下时间为 UTC。实现和内部审查修复后分别用新的临时数据库启动，第二次将库名换成 `review.db`。最初一次本机查询经过代理返回 502，未提交任务，后续用 Python urllib 的 `ProxyHandler({})` 直连回环地址。

```bash
make smoke
work=$(mktemp -d)
export KUBECONFIG="$work/kubeconfig"
kind get clusters  # 只有 kind
kubectl config set current-context kind-mini-ai-gate
scripts/kind/up.sh
scripts/kind/setup-gpu.sh
scripts/kind/verify.sh
kubectl --context kind-mini-ai-gate -n mini-ai-gate get jobs,pods --show-labels
MINI_AI_K8S_PREVIEW=1 .local/bin/platform --mode=k8s --kube-context=kind-mini-ai-gate --namespace=mini-ai-gate --run-seconds=60 --db="$work/cancel.db" --web-dir=web/dist --addr=127.0.0.1:0 --log-level=info
```

- 开始前命名空间为空，节点 Ready，模拟 GPU 可分配量 4 和 2。向启动日志中的地址发送 `POST /api/tasks`，请求体为 `{"name":"cancel-running","requestedGpus":2}`。每 250 毫秒读取 `GET /api/tasks/{id}`，等待 `execution.podPhase=Running` 最多 60 秒。核对 `GET /api/cluster`，发送 `POST /api/tasks/{id}/cancel`，读额度和详情，再次发送相同取消请求。循环执行 `kubectl --context kind-mini-ai-gate -n mini-ai-gate get jobs,pods -o json` 和详情请求，每轮间隔 100 毫秒，限时 30 秒。清空后再取消，并核对事件和额度。
- 首次自测任务 `a6555bde-ba27-47c3-8354-d2deb83fe104` 在 worker2 运行。22:54:41.260 得到 202，重复取消仍为 202。22:54:47.154 观察到 Job、Pod 均已消失且任务为 CANCELED，距首次发起取消约 5.91 秒。再次取消返回 200，额度恢复。
- 修复后任务 `93d58aef-ad4f-4beb-a656-829c72e481a3` 在 worker2 运行，Job 带 `result-sync`。22:59:14.024 得到 202、CANCELING、`changed=true`、`endedAt=null`。22:59:14.037 仍占用 2，剩余 4。22:59:14.064 重复取消得到 202 和 `changed=false`。22:59:14.227 Job 和 Pod 已有删除时间戳，Job 只剩 `foregroundDeletion`，平台仍为 CANCELING。
- 22:59:20.705 同一轮采样看到两个对象均已消失和 CANCELED，耗时约 6.70 秒。只有一条取消请求和一条结束事件，结束事件时间 22:59:20.551，`released={"round":1,"gpus":2}`。再次取消返回 200 和 `changed=false`，占用 0，剩余 6。采样未区分对象实际消失和终态提交的先后。
- 两次平台均以 SIGTERM 结束，退出码 0。重复上述 `get jobs,pods --show-labels` 确认无残留，`scripts/kind/verify.sh` 复核节点 Ready 和 4+2 可分配量。执行 `scripts/kind/clean.sh` 删除本轮集群，`kind get clusters` 仅余原有的 `kind`。临时配置和数据库已清理。

### 内部审查与复核

本次实现和内部审查均由 A 完成，B、C 未参与。规范和规格两项审查都指出了退避问题，下列记录合并同一问题。

- 实现者 A，发现者 A。观测后同一 UID 若被改标签，原 DELETE 的 UID 校验仍可通过。用 fake clientset 模拟版本冲突，修复前删除请求未绑定归属核验时的版本。现在 DELETE 同时携带 UID 和观测到的 `resourceVersion`，冲突后重试且不发 PATCH。
- 实现者 A，发现者 A。用带其他托管者标签的同名 Job 复现了缓存与两次标签列举都为空、任务提前变为 CANCELED。现在两次 List 均空后再按确定名称直接 GET，发现同名冲突时不改对象，记录告警并保留额度。额外读取也有单独的 10 秒超时。
- 实现者 A，发现者 A。直接列举仍有 Job 时，原先先安排 1 秒复查，删除持续返回 503 时实际退避间隔最多 1 秒。用虚拟时间复现后，改为仅在本轮处理成功后安排复查。失败只走限速队列，回归确认间隔能超过 1 秒，删除失败时不移除保护。
- 实现者 A，发现者 A。复核了未记 UID 且同名 Job 已在删除中的情况。若它仍带删除保护，取消可能长期占住额度。按规格“派发与认领”和“取消”第 1 步，此时不得认领、删除或修改对象，保留告警和重试，未采纳跳过认领直接清理的建议。已在 README 标出风险，回归分别验证未记 UID 时拒绝和已记 UID 时继续清理。
- 实现者 A，发现者 A。原来用多个布尔字段表达互斥的锁外动作，存在组合歧义。改为 `TaskAction.Kind` 枚举，创建动作另带任务输入，缓存与创建回报共用删除出口。同步入口的动作断言及 fake clientset 回归通过。
- 实现者 A，发现者 A。成功、失败和取消完成时重复注册调度快照更新。现共用 `scheduleAfterRelease`。注入后继任务放行失败，确认结束事件、额度和放行一起回滚，重试后只放行一次。

### 后续工单

- 留给 07：正式验收例 7 请独立采集。按任务 ID 和托管者跟踪 Job 与 Pod，分别记录消失时刻，同时轮询详情和 `/api/cluster`。用 202 的 `changed=true`、`endedAt=null` 和唯一的 `CANCEL_REQUESTED` 核对受理，取消中仍占额度，重试为 202 且 `changed=false`。按事件类型核对唯一的 `CANCELED` 及 `details.released.round`、`gpus`，清理后重试为 200 且 `changed=false`。06 自测中对象消失和已取消落在同一轮采样，无法据此证明先后。正式证据应保留各自观测时间，分辨不出顺序时如实说明。保留 README 中未记 UID 的同名 Job 已在删除中时可能持续占用额度的限制。

### 外部审查与复核

沿用 04、05 的记法，A 为原实现者，B 代表用户转交的独立审查。

- 实现者 A，发现者 B（写响应时钟）。`changeTask` 额外读取了系统时钟，违反控制台规格中的写响应约定。`WaitSeconds` 优先使用已保存的放行或结束时间，原响应数值正确。移除额外读取后，排队 3 秒才放行的任务在首次取消、重复取消和清理后重试时均返回 3 秒。
- 实现者 A，发现者 B（Pod 归属，合并规范与规格审查的同一发现）。直接列举只剩 Pod、任务未记录 Job UID 时，原测试加上日志断言后未发现告警。现以 WARN 记录任务 ID、Pod 数量及无法核验归属的原因。仍为 CANCELING，保留额度，不写入 Pod 阶段或节点，不修改集群对象。
- 实现者 A，发现者 B（重复取消契约）。用临时 Go 覆盖文件让认领 Job 后的第二次 202 返回 `waitSeconds=-1`，原用例仍通过。现与路由测试共用 OpenAPI 校验，能在 `/task/waitSeconds` 拒绝该响应。正常情况下两次均为 202、`endedAt=null`，`changed` 从 true 变为 false，`jobUid` 从 null 变为已认领的 UID。
- 实现者 A，发现者 B（组件测试事件历史）。两种 `changed` 取值下，新增的时间线断言都只看到取消请求。已补齐模拟详情的提交和放行事件，按顺序核对提交、放行、取消请求。页面代码未改动。
- 实现者 A，发现者 B（调度快照，判断项）。原两条路径均在事务成功后更新快照，未发现行为差异。现共用 `scheduleAfterEnd`，名称覆盖不归还资源的排队取消。同步调整跳过重调度的故障补丁，临时植入后，取消运行任务和严格先来队头取消用例均检出故障。

本轮 `make check`、`make smoke`、`make e2e` 通过，四个故障补丁均通过 `git apply --check`。未重跑 kind。
