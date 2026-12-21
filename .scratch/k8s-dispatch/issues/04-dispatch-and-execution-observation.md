# 04: 派发与执行观测

**What to build:** 任务被放行后，平台尽快为它创建托管 Job，并持续观测这个 Job 和它的 Pod。用户在列表中看到“已放行”及执行标签，依次为“Job 尚未确认”“等待 Pod”“Pod Pending”“Pod Running”；在详情抽屉中看到 Job 名称、UID、Pod 阶段、所在节点和最近一次观测时间；事件历史中出现“Job 已创建”和“Pod 开始运行”，后者的时间取容器的实际启动时间。创建超时、遇到同名对象、记录 UID 的事务失败，这几种情况都按身份规则收敛，不会产生第二个 Job，也不会认领别人的对象。本票还不回写终态。

**Blocked by:** 03

**Status:** resolved

规格：`.scratch/k8s-dispatch/spec.md`（观测、工作队列与同步，包括观测的归属前置条件；派发与认领；观测的持久化与事件；API 契约中的 `execution`；控制台中的执行标签和详情抽屉；验收例 13，20 中缓存命中认领的部分，14 的执行标签部分，16；用户故事 21–30、37、38）

- [x] Job、Pod 事件只把任务 ID 放进单 worker 限速工作队列；放行事务提交后、启动同步完成后，以及每 60 秒扫描数据库时，把 RUNNING 和 CANCELING 任务入队
- [x] `domain` 定义 `k8s` 与 `service` 之间传递的观测和动作类型；`service` 提供按任务同步的入口，在写锁和事务内重读任务，写入应写的内容并返回一个锁外动作。`internal/k8s` 通过 `cmd/platform` 注入的接口调用它，不依赖 `internal/store`
- [x] 派发：只有任务为 RUNNING、没有 UID 且缓存中没有 Job 时，才返回创建动作；CANCELING 和终态任务永远不返回创建动作。满足条件时，由映射以托管形态生成 Job 并创建，参数取自命名空间和运行秒数启动参数；集群请求超时 10 秒；持有写锁或事务未结束时不发起网络请求
- [x] 认领：AlreadyExists、创建超时、缓存命中但数据库没有 UID，三种情况都核对名称、托管者、任务 ID 和执行轮次，并要求对象没有删除时间戳；相符才幂等记录 UID 和“Job 已创建”事件，不相符就不认领、不删除，记日志后退避重试
- [x] 观测的归属前置条件：已记录 UID 时 Job 的 UID 必须相同；Pod 按所属 Job 的控制器 UID 核对。不满足时不写入、不修改对象，只记日志
- [x] 执行信息只在变化时写入；首次观测到容器已启动（运行中或已终止的容器状态带启动时间）时，写一条“Pod 开始运行”事件（带节点名），时间取容器启动时间
- [x] API：任务视图新增 `execution`，模拟模式为 null；K 模式下 `placement` 恒为 null；新增“Job 已创建”和“Pod 开始运行”两种事件。契约、生成类型、请求封装和路由测试同步
- [x] 控制台：执行标签按规格的显示规则；详情抽屉新增执行信息分区；事件历史显示新增的事件类型
- [x] 测试：
  - fake clientset：验收例 13（身份相符、托管者不符、带删除时间戳）、创建超时后认领、身份不符时不认领
  - 验收例 20 的前半部分（真实 SQLite + 故障注入）：记录 UID 的事务失败后，缓存中出现身份相符的 Job，下一次同步记录 UID 和事件，不重复创建
  - 观测前置条件：UID 不同的 Job、不属于已记录 Job 的 Pod 都被忽略
  - 组件测试：执行标签的各种状态和详情分区
- [x] 开发者用预览开关在 kind 上自测一次派发（相当于验收例 4），使用独立的临时数据库，命令和观察记在 Comments（不作为正式证据）。本票还不能移除删除保护，自测结束时须按名称、归属标签和 UID 核对本轮对象，用带 `test` 前置条件的 JSON Patch 移除 `result-sync` 后删除，确认命名空间内没有残留的平台 Job 和 Pod
- [x] `make check`、`make smoke`、`make e2e` 通过；README 中 K 模式的状态按功能语言更新
- [x] 审查发现按 `agent-prompts.md` 第 6 节追加到本票 Comments，逐条写明实现者和发现者（A、B、C）

## Comments

- 来自 01：`k8s.CreateOrClaim` 接收调用方构造的 Job，门禁只在 AlreadyExists 后读取，同名对象正在删除时优先报告 Terminating。平台用 `jobmanifest.NewJob` 的 Managed 形态，还须处理创建超时后的直接读取和缓存命中认领，核对名称、三个归属标签及删除时间戳。保留门禁超时返回 Unknown 的行为。
- 来自 02：`internal/k8s` 的工作项已经能表示任务 ID（`workItem`），但 Job、Pod informer 还没有事件处理函数，`processNext` 会直接 `Forget` 非容量项。须补上：Job 和 Pod 事件入队任务 ID、`TaskSync` 的按任务同步入口、首次同步后把 RUNNING 和 CANCELING 任务入队一次、每 60 秒扫描。`config` 已经按 K 模式校验 `Namespace` 和 `RunSeconds`，派发时作为映射参数传入。集群请求用 `internal/k8s/client.go` 的 10 秒 `requestTimeout`，按请求设置 context，不要设置 `rest.Config.Timeout`，否则会中断 watch。
- 来自 03：`service.UpdateCapacity` 在首次完整快照上执行启动调度，早于 `RunWorker`。提交、排队取消和容量变化都可能放行多个任务，须在事务提交成功后再入队，回滚不入队。`tasks.execution_round` 对应 `domain.Task.Round`，未放行为 0（库内 NULL），放行为 1。补齐 `job_uid`、`pod_phase`、`pod_node`、`observed_at` 的读写和 `execution` 契约后，把 `taskLocation` 的“Job 尚未确认”换为按 UID 和 Pod 观测显示。任务申请量是 int64，只对已放行且满足单节点上限的任务转换为映射所需的 int。
- 来自 03：在空库首次观测后、绑定端口期间，若数据库已由另一启动流程初始化，`Service.Start` 重检时也会放行任务。此时 worker 可能已经启动，须将这次放行的任务在事务提交成功后入队，回滚不入队。

### 验证结果

- 实现者 A。验收例 13、14 的执行标签和详情、16、20 的缓存认领部分通过。fake clientset 验证了同名认领、创建超时后的直接读取、身份冲突与删除中的对象退避重试。真实 SQLite 在写入 JOB_CREATED 时注入失败，回滚后从缓存认领同一 UID，恢复时没有第二次创建或直接读取。任务仍为 RUNNING，终态处理由 05 验收。
- 提交、排队取消、容量变化和启动重检的放行只在事务提交后入队。启动扫描和 60 秒扫描用虚拟时间验证。Job 增删改入队和定时扫描在竞态检查下连续通过 10 次。服务测试覆盖错误的 Job UID、执行轮次和 Pod 控制器、取消期间迟到的 UID、短任务和重启查询。
- 修复前后 `make check`、`make smoke`、`make e2e` 均通过。包含 Go 竞态检查、108 个前端用例、24 个脚本用例、端到端中断清理和契约生成核对。健康检查、系统信息、首页均返回 200，SIGTERM 退出码 0，Chromium 模拟任务生命周期通过。未开启预览时 K 模式仍拒绝启动。32 位 Go 目标的执行契约、int64 申请量及同步用例通过。四个可靠性实验补丁均通过 `git apply --check`。
- 模拟模式的 `execution` 为 null。K 模式未放行时返回各字段为 null 的对象，放行后给出轮次和确定的 Job 名称。确认 UID 或 Pod 阶段、节点发生变化时推进 `observedAt`，重复观测不刷新时间。

### kind 开发自测（验收例 4，不作为正式证据）

2026-12-20 使用本机 Docker、模拟 GPU 和单独的临时 kubeconfig。用 `kind get clusters` 确认不存在 `mini-ai-gate` 后建群。两轮都用独立的空库，先核对命名空间中没有平台对象。以下是启动命令，复跑时每轮重新分配 `CASE_DB`。

```bash
work=$(mktemp -d)
export KUBECONFIG="$work/kubeconfig"
kubectl config set current-context kind-mini-ai-gate
scripts/kind/up.sh
scripts/kind/setup-gpu.sh
scripts/kind/verify.sh
kubectl --context kind-mini-ai-gate -n mini-ai-gate get jobs,pods -l mini-ai-platform.io/managed-by=mini-ai-platform
export CASE_DB=$(mktemp -d "$work/case.XXXXXX")/platform.db
MINI_AI_K8S_PREVIEW=1 .local/bin/platform --mode=k8s --kube-context=kind-mini-ai-gate --namespace=mini-ai-gate --run-seconds=60 --db="$CASE_DB" --web-dir=web/dist --addr=127.0.0.1:0
```

- 用 `make smoke` 构建平台和页面。按日志给出的监听地址，用 Node 的 `fetch` 向 `POST /api/tasks` 提交 `{"name":"dispatch-check","requestedGpus":2}`，每 200 毫秒请求 `GET /api/tasks/{id}`，等待 Running 和 POD_STARTED，最多 30 秒。两轮提交都返回 201、RUNNING、轮次 1、空 UID 和空 placement，随后观察到 Pending、Running。
- 首轮任务 `869aee0c-e2b3-40be-8fcd-ef6641a1d334`，Job UID `504b65f3-a0bd-4d00-817a-ff62d8098148`，容器于 21:59:56 UTC 启动。审查修复后复验任务 `64e741ed-4bb0-4c4b-8217-edc1acde099c`，Job UID `ceeda40b-d8f5-45c0-bfc6-56546293db95`，22:04:35.808 UTC 放行，22:04:36 UTC 启动。两次均在 `mini-ai-gate-worker2`。JOB_CREATED 带正确 UID，POD_STARTED 的节点和时间与集群中 task 容器的节点和 `state.running.startedAt` 一致。两条事件各一次。Chromium 在 1440 和 390 像素宽度下均看到“已放行”和“Pod Running”，打开抽屉可核对 Job 名称、UID、Pod 阶段、节点、最近观测和事件历史。
- 两轮均先向平台发送 SIGTERM，退出码 0。用 `kubectl --context kind-mini-ai-gate -n mini-ai-gate get jobs,pods -o json` 复核本轮 Job、Pod 的名称、各自 UID、三个标签及 Pod 控制器 UID。对 `mini-ai-t<任务 ID>-r1` 用 `kubectl patch job "$name" --type=json -p "$patch"`，同一补丁依次 test 名称、UID、managed-by、task-id、round 和 `/metadata/finalizers/0` 的值 `mini-ai-platform.io/result-sync`，再 remove 该位置。随后用 `kubectl delete --raw "/apis/batch/v1/namespaces/mini-ai-gate/jobs/$name" -f -`，输入 Background 和本轮 `preconditions.uid`。两条命令均显式使用上述上下文和命名空间。等待删除后 `kubectl --context kind-mini-ai-gate -n mini-ai-gate get jobs,pods --show-labels` 两次都为空，`scripts/kind/verify.sh` 均确认两个工作节点 Ready 且可分配量为 4、2。最后执行 `scripts/kind/clean.sh`，原有的 `kind` 集群保留，临时库和临时配置已清理。

### Standards（内部规范审查）

- 实现者 A，发现者 A。检查多 Pod 选择逻辑发现，新 Pod 会遮住旧 Pod 的启动时间，同秒创建的 Pod 还可能随缓存遍历顺序改变显示。已按创建时间和名称稳定排序，当前阶段与首次启动分开选取。复现和验证见下方规格审查。
- 实现者 A，发现者 A。核对架构 §6 时发现补录启动事件也会重写未变化的阶段和节点。已拆开事件与快照写入，触发器复验通过。
- 实现者 A，发现者 A。服务的包级告警绕过平台日志格式和级别。已注入运行期日志器，验证告警含任务 ID、实际与预期控制器 UID。
- 实现者 A，发现者 A。设计说明第 4 问与摘要进度不一致，Node 通知被写成任务 ID。已同步正文，区分容量重算项与任务 ID，保留正式证据的待验收标记。
- 实现者 A，提出者 A。原 `started` 变量实际表示是否需要补记事件。已在独立的事件写入函数中按是否已记录命名为 `recorded`。
- 实现者 A，提出者 A。缓存认领测试重复了 SQLite 故障注入逻辑。已共用 `servicetest.InjectWriteFailure`，核实返回的错误命中指定触发器。
- 实现者 A，提出者 A。未单独封装三处入队记录器。每处只有局部切片和一行追加回调，测试可直接检查提交前后的顺序。
- 实现者 A，提出者 A。保留 `domain.Task` 上的轮次与执行字段，沿用 03 的 `Task.Round` 和现有存储扫描方式。HTTP 视图已经用独立对象区分执行观测时间和查询时间。

### Spec（内部规格审查）

- 实现者 A，发现者 A。用同一 Job 的新 Pending Pod 与带启动时间的已终止 Pod 复现遗漏。修复前只有三条事件。修复后保留最新 Pod 的阶段和节点，用最早可见的启动时间及对应节点补录一次 POD_STARTED，重复同步仍为四条事件。
- 实现者 A，发现者 A。用 SQLite `BEFORE UPDATE OF pod_phase, pod_node` 触发器复现迟到启动时间导致的重复写入。修复后仅补事件，重复观测和重启均保持快照不变。
- 实现者 A，发现者 A。规格与设计说明的实现进展不一致，已修正第 4 问。正式 kind 证据由 07 提供。

两项内部审查分别提出 4 个规范问题和 4 条维护性建议、3 个规格问题，两个维度均发现多 Pod 时可能漏记启动事件。B、C 未参与本轮内部审查。

### 后续工单

- 留给 05：在 `observeJob` 和 `domain.ObservedJob` 补充 Job 条件与删除保护信息。缓存认领和创建回报均经过 `Service.SyncTask`，记录 UID 后应在同一次同步中继续判断终态，并处理回报返回的锁外动作。终态分支需允许已记录 UID 的迟到 Pod 进入 `recordPods`，保留当前阶段与首次启动事件分开选取的规则。扩展 `TestObserverRecoversClaimFromCacheWithoutAnotherCreate` 验证已有 Complete 的情形。放行入队已由 `scheduleQuota` 注册 `Tx.AfterCommit`，勿重复入队。执行契约、读取和详情已有 `failureReason`，仍须写入失败原因并验证失败展示。
- 留给 06：创建或直接读取后的第二次 `SyncTask` 当前只检查错误。接入取消时还要执行它返回的删除动作。CANCELING 已可记录迟到的 UID，CANCELED 目前会提前返回，需补齐迟到 Job 清理。取消意图提交后可用 `Tx.AfterCommit` 通知队列，回调仅入队。取消确认仍需绕过缓存直接列举。HTTP 入口现为 `handler.changeTask`，返回 202 时避免解引用空的 `EndedAt`。
- 留给 07：正式证据请从 `execution.jobName`、`jobUid`、`podPhase`、`podNode`、`observedAt` 核对执行信息。JOB_CREATED 带 `details.jobUid`，POD_STARTED 带 `details.nodeName`，按 task 容器的 `startedAt` 核对时间。事件按写入顺序排列。04 的两次预览自测仅作开发验证，正式证据仍须独立采集，更新设计说明时同步摘要、分工图和第 4 问的开发进展。

### 外部审查与复核

沿用常规票分工，原实现者为 A，用户转交的独立审查记为 B。

- 实现者 A，发现者 B（归属异常重试）。fake clientset 中同名 Job 的轮次标签为 2。已记录 UID 的 RUNNING 任务在 250 毫秒虚拟时间内产生 6 条重试告警。原先缓存校验直接返回错误，跳过了服务的任务重读。现将身份冲突传给服务，在锁内按状态和 UID 处理。相同条件下只告警一次，未记录 UID 时仍退避重试。两组都没有修改对象或认领错误的 Job。
- 实现者 A，发现者 B（展示说明）。对照规格和组件测试，列表已用执行标签显示 Pod 阶段。已修正架构 §4，明确详情显示阶段原文，资源视图不显示 Pod 阶段。保留页面行为。
- 实现者 A，提出者 B（容器名）。清单生成与启动观测各自写死了 `"task"`。现共用 `jobmanifest.TaskContainerName`，清单契约断言与观测测试的容器名仍用独立字面量。
- 实现者 A，提出者 B（时间参数）。核对列表、详情、提交和任务变更四处调用后，将等待时长的计算基准改名为 `asOf`。提交和变更响应也会传入事件时间。`execution.observedAt` 仍取持久化快照的变化时间。
- 实现者 A，发现者 B（同秒替代 Pod）。fake clientset 和真实 SQLite 复现了旧 Pod 正在删除或已失败时，快照仍显示旧节点，启动事件已指向新节点。创建时间相同时改为优先选未进入删除流程且未到终态的 Pod，最后按名称排序。仍从所有归属相符的 Pod 中选首次启动时间。

用 Go overlay 在修复前的实现上复跑新增测试，两项行为问题均复现。修复后两项回归和首次启动事件用例在竞态检查下连续通过 10 轮。`make check`、`make smoke`、`make e2e` 和四个可靠性实验补丁的 `git apply --check` 通过。本轮未重跑 kind。
