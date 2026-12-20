# 04: 派发与执行观测

**What to build:** 任务被放行后，平台尽快为它创建托管 Job，并持续观测这个 Job 和它的 Pod。用户在列表中看到“已放行”及执行标签，依次为“Job 尚未确认”“等待 Pod”“Pod Pending”“Pod Running”；在详情抽屉中看到 Job 名称、UID、Pod 阶段、所在节点和最近一次观测时间；事件历史中出现“Job 已创建”和“Pod 开始运行”，后者的时间取容器的实际启动时间。创建超时、遇到同名对象、记录 UID 的事务失败，这几种情况都按身份规则收敛，不会产生第二个 Job，也不会认领别人的对象。本票还不回写终态。

**Blocked by:** 03

**Status:** ready-for-agent

规格：`.scratch/k8s-dispatch/spec.md`（观测、工作队列与同步，包括观测的归属前置条件；派发与认领；观测的持久化与事件；API 契约中的 `execution`；控制台中的执行标签和详情抽屉；验收例 13，20 中缓存命中认领的部分，14 的执行标签部分，16；用户故事 21–30、37、38）

- [ ] Job、Pod 事件只把任务 ID 放进单 worker 限速工作队列；放行事务提交后、启动同步完成后，以及每 60 秒扫描数据库时，把 RUNNING 和 CANCELING 任务入队
- [ ] `domain` 定义 `k8s` 与 `service` 之间传递的观测和动作类型；`service` 提供按任务同步的入口，在写锁和事务内重读任务，写入应写的内容并返回一个锁外动作。`internal/k8s` 通过 `cmd/platform` 注入的接口调用它，不依赖 `internal/store`
- [ ] 派发：只有任务为 RUNNING、没有 UID 且缓存中没有 Job 时，才返回创建动作；CANCELING 和终态任务永远不返回创建动作。满足条件时，由映射以托管形态生成 Job 并创建，参数取自命名空间和运行秒数启动参数；集群请求超时 10 秒；持有写锁或事务未结束时不发起网络请求
- [ ] 认领：AlreadyExists、创建超时、缓存命中但数据库没有 UID，三种情况都核对名称、托管者、任务 ID 和执行轮次，并要求对象没有删除时间戳；相符才幂等记录 UID 和“Job 已创建”事件，不相符就不认领、不删除，记日志后退避重试
- [ ] 观测的归属前置条件：已记录 UID 时 Job 的 UID 必须相同；Pod 按所属 Job 的控制器 UID 核对。不满足时不写入、不修改对象，只记日志
- [ ] 执行信息只在变化时写入；首次观测到容器已启动（运行中或已终止的容器状态带启动时间）时，写一条“Pod 开始运行”事件（带节点名），时间取容器启动时间
- [ ] API：任务视图新增 `execution`，模拟模式为 null；K 模式下 `placement` 恒为 null；新增“Job 已创建”和“Pod 开始运行”两种事件。契约、生成类型、请求封装和路由测试同步
- [ ] 控制台：执行标签按规格的显示规则；详情抽屉新增执行信息分区；事件历史显示新增的事件类型
- [ ] 测试：
  - fake clientset：验收例 13（身份相符、托管者不符、带删除时间戳）、创建超时后认领、身份不符时不认领
  - 验收例 20 的前半部分（真实 SQLite + 故障注入）：记录 UID 的事务失败后，缓存中出现身份相符的 Job，下一次同步记录 UID 和事件，不重复创建
  - 观测前置条件：UID 不同的 Job、不属于已记录 Job 的 Pod 都被忽略
  - 组件测试：执行标签的各种状态和详情分区
- [ ] 开发者用预览开关在 kind 上自测一次派发（相当于验收例 4），使用独立的临时数据库，命令和观察记在 Comments（不作为正式证据）。本票还不能移除删除保护，自测结束时须按名称、归属标签和 UID 核对本轮对象，用带 `test` 前置条件的 JSON Patch 移除 `result-sync` 后删除，确认命名空间内没有残留的平台 Job 和 Pod
- [ ] `make check`、`make smoke`、`make e2e` 通过；README 中 K 模式的状态按功能语言更新
- [ ] 审查发现按 `agent-prompts.md` 第 6 节追加到本票 Comments，逐条写明实现者和发现者（A、B、C）

## Comments

- 来自 01：`k8s.CreateOrClaim` 接收调用方构造的 Job，门禁只在 AlreadyExists 后读取，同名对象正在删除时优先报告 Terminating。平台用 `jobmanifest.NewJob` 的 Managed 形态，还须处理创建超时后的直接读取和缓存命中认领，核对名称、三个归属标签及删除时间戳。保留门禁超时返回 Unknown 的行为。
- 来自 02：`internal/k8s` 的工作项已经能表示任务 ID（`workItem`），但 Job、Pod informer 还没有事件处理函数，`processNext` 会直接 `Forget` 非容量项。须补上：Job 和 Pod 事件入队任务 ID、`TaskSync` 的按任务同步入口、首次同步后把 RUNNING 和 CANCELING 任务入队一次、每 60 秒扫描。`config` 已经按 K 模式校验 `Namespace` 和 `RunSeconds`，派发时作为映射参数传入。集群请求用 `internal/k8s/client.go` 的 10 秒 `requestTimeout`，按请求设置 context，不要设置 `rest.Config.Timeout`，否则会中断 watch。
- 来自 03：`service.UpdateCapacity` 在首次完整快照上执行启动调度，早于 `RunWorker`。提交、排队取消和容量变化都可能放行多个任务，须在事务提交成功后再入队，回滚不入队。`tasks.execution_round` 对应 `domain.Task.Round`，未放行为 0（库内 NULL），放行为 1。补齐 `job_uid`、`pod_phase`、`pod_node`、`observed_at` 的读写和 `execution` 契约后，把 `taskLocation` 的“Job 尚未确认”换为按 UID 和 Pod 观测显示。任务申请量是 int64，只对已放行且满足单节点上限的任务转换为映射所需的 int。
- 来自 03：在空库首次观测后、绑定端口期间，若数据库已由另一启动流程初始化，`Service.Start` 重检时也会放行任务。此时 worker 可能已经启动，须将这次放行的任务在事务提交成功后入队，回滚不入队。
