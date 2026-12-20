# 03: 按额度放行与 K 模式任务契约

**What to build:** 在 K 模式下，用户提交的**任务**按**额度**放行：申请量不超过剩余额度且不超过最大单节点可分配量时进入 RUNNING，页面显示为“已放行 · Job 尚未确认”；否则排队，排队原因只有**总量不足**和**被队头阻塞**。超过最大单节点可分配量的申请在提交时被拒绝，没有合格节点时例外，任务照常排队。K 模式下请求完成一律返回 `COMPLETE_NOT_SUPPORTED`，页面上的“完成”按钮被禁用并说明原因。任务状态枚举、状态计数和事件形态为后续的取消中和失败做好准备。模拟模式除状态筛选这一处已登记的变化外，行为不变。本票还不创建 Job。

**Blocked by:** 02

**Status:** resolved

规格：`.scratch/k8s-dispatch/spec.md`（状态与转换；启动与参数中的启动调度；放行与额度容量模型；观测的持久化与事件中的迁移；API 契约中的状态枚举、`statusCounts`、状态筛选、排队原因、放行事件、完成和错误码；控制台中的状态显示和“完成”按钮；验收例 2、3、11、17，12 中不涉及终态的部分，22 中列表与放行事件的部分，16；用户故事 11–14、17–20、52–54、57）

- [x] 新增迁移：任务状态取值加入 CANCELING 和 FAILED，按迁移规则重建任务表并保留外键和现有数据；新增执行信息列（执行轮次、Job UID、Pod 阶段、Pod 所在节点、最近一次观测时间、失败原因）。新库、旧库升级和历史查询都要测试
- [x] `domain` 的转换表加入 K 模式的转换和非法转换（CANCELING 转为 COMPLETED 或 FAILED、终态转为其他状态、QUEUED 转为 FAILED 或 CANCELING）
- [x] 调度器新增额度容量模型：只接收合格节点可分配总量、最大单节点可分配量和已放行额度，不输出放置；已放行额度取 RUNNING 和 CANCELING 任务的申请量之和；剩余额度不小于 0。总量不足和被队头阻塞的判定按规格，被队头阻塞的前提是任务本身满足放行条件
- [x] 调度触发点：提交、排队任务被取消、容量变化、启动；本票之后的票会加入首次终态。容量下降时不中断已放行的任务
- [x] 启动调度使用票 02 在监听前初始化的容量，在监听端口之前完成
- [x] 提交上限按最近一次观测到的最大单节点可分配量；为 0 时不校验，任务进入队列
- [x] 放行事务记录执行轮次 1，不访问集群；放行事件的 `details` 在 K 模式下为执行轮次和取得的 GPU 额度
- [x] API 契约：状态枚举新增 CANCELING 和 FAILED；状态筛选在两种模式下都接受这两个值，模拟模式返回空结果，对应的模拟模式测试改用其他非法值；`statusCounts` 返回六个状态，没有任务的填 0；K 模式的排队原因中 `totalFree` 表示剩余额度、`maxNodeFree` 为 null，可选字段 `maxNodeAllocatable` 只在 K 模式出现；K 模式下对任何已存在的任务请求完成返回 409 `COMPLETE_NOT_SUPPORTED`，并先于状态冲突判断
- [x] 控制台：K 模式的排队原因按额度措辞显示，总量不足时写出剩余额度和最大单节点可分配量（用户故事 19），不出现“全局空闲”“单节点最多空闲”等槽位口径的说法；K 模式下 RUNNING 显示为“已放行”，未记录 Job UID 时执行标签为“Job 尚未确认”；“完成”按钮一律禁用，悬停提示“Kubernetes 模式下任务由集群结束”；状态筛选和计数包括取消中与失败
- [x] K 模式额度的独立不变量检查（已放行额度等于 RUNNING 和 CANCELING 任务的申请量之和），与现有不变量检查放在一起
- [x] 测试：验收例 2、3、11、17，以及 22 中列表 `statusCounts` 和放行事件形态的部分。并发与回滚使用真实 SQLite
  - 验收例 11 中 CANCELING、COMPLETED 状态的任务用预置的数据库状态构造（这两种状态要到票 05、06 才能自然产生）
  - 验收例 12 只测本票负责的部分：容量下降、恢复后剩余额度仍为 0、排队原因、已放行任务不变。“A 结束后 C 在同一事务内放行”由票 05 测试
  - 启动后立即提交 5 GPU 的任务（合格节点 4 和 2），返回 400 `GPU_REQUEST_EXCEEDS_LIMIT`
- [x] 契约变化波及的演示脚本和测试同步修改，运行一次 `make demo` 回归并在 Comments 记录结果
- [x] README 和 `docs/guide.md` 中顶栏显示的 schema 版本随新迁移同步更新
- [x] `make check`、`make smoke`、`make e2e` 通过；README 中 K 模式的状态按功能语言更新
- [x] 审查发现按 `agent-prompts.md` 第 6 节追加到本票 Comments，逐条写明实现者和发现者（A、B、C）

## Comments

- 来自 02：K 模式的 `Resume` 只核对模式。容量由 `StartObserver` 在 `RunWorker` 和监听之前同步交给 `service.UpdateCapacity`。启动调度须在这之后、监听之前于写锁内执行，并恢复 K 模式监听失败时的调度日志（`cmd/platform/main.go` 现在只在模拟模式记录）。`UpdateCapacity` 现在每次都保存完整快照，只在写锁内保存，不调度；容量变化触发的调度应比较合格节点可分配总量和最大单节点可分配量。`store.AdmittedGPUs` 和契约中 `QuotaCluster.admitted` 的描述只计 RUNNING，加入 CANCELING 后两处要一起改，并与调度器的已放行额度保持同一口径；剩余额度用 `domain.ClusterCapacity.Remaining`。K 模式的 `Submit` 现在读取空拓扑的 `MaxNodeCapacity`，`MAX(capacity)` 为 NULL 时扫描失败，所有提交都返回 500 `INTERNAL`，须改为最近观测的最大单节点可分配量，并实现没有合格节点时的例外。K 模式概览中“已放行额度”紧挨 RUNNING 计数，RUNNING 改称“已放行”后两者要能区分。`servicetest.CheckInvariants` 按槽位核对，不适用于 K 模式库。

### 验证结果

- 实现者 A。真实 SQLite 覆盖新库、旧库升级、外键和历史查询、并发提交、容量变化、写入回滚与重试。验收例 2、3、11、17 以及 12 和 22 的本票部分通过。验收例 11 预置 CANCELING、COMPLETED、FAILED、CANCELED，另经提交产生 RUNNING、QUEUED。六种状态请求完成均返回 409 `COMPLETE_NOT_SUPPORTED`，不存在的任务仍返回 404。
- 启动测试使用 fake clientset。合格节点为 4 和 2 时，首个 5 GPU 请求返回 400 `GPU_REQUEST_EXCEEDS_LIMIT`，上限为 4。已有排队任务在监听前完成调度，监听失败时可查到提交结果和日志。未设置预览开关仍拒绝 K 模式启动。
- `make check` 通过，包括 Go 竞态测试、103 个前端测试、24 个 Node.js 脚本测试、端到端中断清理和契约生成核对。`make smoke` 的健康检查、系统信息和首页均为 200，SIGTERM 后退出码为 0。`make e2e` 的 Chromium 模拟任务生命周期用例通过。
- `make demo` 通过。模拟模式 AC-01 至 AC-06 及资源碎片场景的状态、槽位、排队原因和新增的六状态计数核对均通过，取消中和失败计数为 0。
- 本票没有创建 Job，未运行 kind 或真实 GPU 实验。未进行 B、C 外部审查。

### 内部审查及处理

- 实现者 A，发现者 A（规范与规格审查）。容量变化触发的调度失败后，提交仍可沿用旧上限或在缩容后超发。用 SQLite 触发器和取消的事务分别复现。已分开保存最近观测与上次成功调度的快照，提交按最近观测校验和放行，队列解释对应已提交的调度结果。同一快照可重试，两个回归用例均通过。
- 实现者 A，发现者 A（规范与规格审查、Chromium 复现）。系统和资源请求均失败时，已放行任务显示 RUNNING，完成按钮可点击。改为缺少这两项数据时从任务识别额度模式。组件测试和 Chromium 复验均显示“已放行”“Job 尚未确认”，按钮已禁用。
- 实现者 A，发现者 A（规格复查）。仅从任务识别模式后切到空的失败筛选，会丢失筛选项并显示槽位概览。已保留识别结果，系统或资源信息到达时优先使用，空筛选回归通过。
- 实现者 A，发现者 A（规范与规格审查）。无合格节点时，32 位构建会将最大 int64 申请截成 2147483647，浏览器还会舍入超出安全整数范围的数值。已让申请量按 int64 贯穿提交、存储和比较，页面以数字原文展示超大申请。修复前后用 `GOARCH=386 go test ./internal/httpapi -run TestQuotaQueuesFullInt64` 和前端列表、详情、提交事件用例核对。缺少 JSON 数字原文支持的浏览器提示超出精确显示范围。
- 实现者 A，发现者 A（规范审查，维护性建议）。列表和详情重复判断状态显示，已共用 `TaskStatusTag`。容量未初始化的检查已集中到 `requireCapacity`。状态筛选和计数初始化已共用 `domain.TaskStatuses`。相关类型检查与回归通过。
- 实现者 A，发现者 A（复现入口核对）。写锁与终态读取代码变化导致 `remove-lock.patch`、`read-before-write.patch` 无法应用。已更新这两个补丁，四个可靠性补丁均通过 `git apply --check`，在独立临时副本中逐个应用并编译服务、存储及平台入口测试通过。没有复跑完整的可靠性植入实验，原始证据未改动。
- 实现者 A，发现者 A（规格审查）。内部审查时本票尚无演示记录，按约定在回归和修复完成后补录，见上方验证结果。

### 后续工单

- 留给 04：`service.UpdateCapacity` 在首次完整快照上执行启动调度，早于 `RunWorker`。提交、排队取消和容量变化都可能放行多个任务，须在事务提交成功后再入队，回滚不入队。`tasks.execution_round` 对应 `domain.Task.Round`，未放行为 0（库内 NULL），放行为 1。补齐 `job_uid`、`pod_phase`、`pod_node`、`observed_at` 的读写和 `execution` 契约后，把 `taskLocation` 的“Job 尚未确认”换为按 UID 和 Pod 观测显示。任务申请量是 int64，只对已放行且满足单节点上限的任务转换为映射所需的 int。
- 留给 05：放行事件已用 `TaskQuota`（`round`、`gpus`），结束事件的 `released` 复用该形态。`Tx.AdmittedGPUs` 在事务内汇总 RUNNING 和 CANCELING。首次终态须在同一事务调用 `schedule`，提交成功后使 `scheduled` 对应本轮 `observed`，回滚保留上次已提交的队列解释。补齐验收例 12 的结束后放行、22 的结束事件，并扩展 `servicetest.CheckQuotaInvariants` 核对每项终态只有一条结束事件。`failure_reason` 列已建。
- 留给 06：`service.endTask` 当前只允许 K 模式排队任务同步取消，RUNNING 由转换表拒绝直接转 CANCELED，CANCELING 有临时冲突分支。接入异步取消时替换这两处处理，保留额度直到确认清理完成。`httpapi.changeTask` 目前解引用 `EndedAt`，202 必须允许为空。排队取消仍为 200、`released` 为 null，清理完成后用 `TaskQuota` 归还。控制台补齐取消中按钮及 202 反馈。修改终态读取后核对 `scripts/task-reliability/` 中各补丁仍可应用。
