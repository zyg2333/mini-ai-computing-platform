# 任务可靠性验证证据

> 下文沿用[不变量检查](../../internal/service/servicetest/invariants.go)的编号。I2 检查运行任务的槽位归属和数量，I3 检查非运行任务不占槽位，I6 核对任务状态与事件序列，I8 检查按当前队列规则可以放行的任务是否仍在排队。

## 植入缺陷的预期（运行前写下）

| 缺陷 | 预期 | 预期由谁发现 |
|---|---|---|
| A 只删写锁 | 测不出，属于等价变异 | 无。理由：存储只有一个连接，写事务在开始时就取得写锁，任务状态也在写事务内读取，所以数据库本身已经把写操作串行化 |
| B 删锁加先读后写 | 能检出，但表现为输者收到内部错误而不是状态冲突，不会重复归还 | 验收例 1、2。存储层写终态和放行时都带“状态仍为读到的值”的条件，输者的写入影响 0 行而失败 |
| 跳过重调度 | 能检出 | 完成规格的验收例 2 和 6，以及随机不变量的 I8。与上游预测“只有验收例 2 和 6 能发现”不同 |
| 重复释放 | 能检出。重复完成 A 会清空已分配给 C 的 node-a/0，全局空闲从 3 个变成 4 个，C 仍为 RUNNING 却没有槽位 | 完成规格验收例 1（AC-05：重复完成后仍空闲 3 个，C 仍占 node-a/0）；不变量 I2；随机序列对无变化步骤的“状态不变”断言 |

以上预期原样摘自[任务可靠性规格](../../.scratch/task-reliability/spec.md)。表中的“完成规格”指[任务完成与取消](../../.scratch/task-lifecycle-completion/spec.md)。

## 复现 REQ-019

在仓库根目录运行以下命令。需要 Git、[项目指定的 Go 和 Node.js](../../README.md)、可用的 CGO 和 C 编译器，以及监听本地临时端口的权限。无需前端依赖、集群或 GPU。

```sh
node scripts/task-reliability.mjs
```

[脚本](../../scripts/task-reliability.mjs)固定启动时的 HEAD，从该提交依次为基准和四个缺陷建立各自的临时工作树。每棵树最多应用一个已提交的补丁，运行结束后删除。调用者未提交的业务代码和补丁修改不会参与实验。默认只向终端输出。若要保留 Go 原始事件，改用以下命令。用启动时的本地时间（年月日时分秒）作为运行编号。编号重复时，`mkdir` 失败并阻止写入旧目录。

```sh
run=".local/reports/task-reliability/$(date +%Y%m%d%H%M%S)"
mkdir -p .local/reports/task-reliability &&
  mkdir "$run" &&
  node scripts/task-reliability.mjs --verbose >"$run/run.log" 2>&1
```

每个版本在临时工作树中执行以下测试。

```sh
# 基准和四个缺陷各跑 1 轮完整测试
go test -race -count=1 -json ./internal/... ./cmd/platform

# 基准、A、B 各追加 20 轮并发测试
go test -race -count=1 -json ./internal/service -run '^TestConcurrent(CompleteAndCancel|Completions)$'
```

每个版本先跑完整测试。同版本的追加轮次分批并行，每轮都是独立的 Go 测试进程。每批取 Node.js 报告的可用并行度与 10 的较小值。本次每批 10 轮。机器负载和并行度会影响并发时序，复跑时胜者分布与单次失败数可能变化。`-json` 包含详细输出和测试报错标记，`-count=1` 禁用测试结果缓存。脚本取消设置 `TASK_RELIABILITY_EXTRA_SEEDS`，完整测试使用种子 1–20。

基准任一轮失败则整次实验无效。补丁无法应用时立即报错退出。基准通过的测试在补丁下断言失败或报告数据竞争，才计为检出。正常结束的测试若因 SQLite 锁冲突而断言失败，计入检出。仅在普通日志里提及锁冲突不计。

编译失败、环境异常（如端口监听失败、磁盘已满）、超时或 panic 中断测试时，整轮无效，即使此前已有断言失败也不计入检出率。脚本根据 Go 报错文本识别环境异常，忽略 `, want ` 后的期望值，`busy_timeout` 等参数名中的 `timeout` 也不会触发超时判定。检出本身不会让脚本以非零状态退出，实验无效会。

## 实测基准与并发胜者

三次实验均在 2026-12-19（UTC−06:00）运行，使用 Linux amd64、Go 1.27.5 和 Node.js 24.14.1。原始日志只保存在本地。下文的并发和植入缺陷数据仅取自第二次复跑。

| 实验 | 受测提交 | Go 事件起止时间 | 本地原始输出 |
|---|---|---|---|
| 初次实验 | `a5b1de04541c` | 12:53:18–13:02:11 | `.local/reports/task-reliability.log` |
| 第一次复跑 | `99ee1b6648f1` | 13:20:06–13:29:10 | `.local/reports/task-reliability/20261219132006/run.log` |
| 第二次复跑 | `e3ecac54813b` | 13:45:58–13:54:46 | `.local/reports/task-reliability/20261219134558/run.log` |

第一次复跑前，脚本调整了运行环境隔离和失败判定。第二次复跑前，脚本收窄了环境异常的匹配范围，并将基准验证从补丁循环中分离。三次实验使用相同的四个补丁、Go 业务代码和 Go 测试，每次均先执行无补丁基准，再逐个独立植入缺陷，每次 65 轮全部有效。

未打补丁的完整测试和 20 轮追加并发测试全部通过。每轮的[两个服务用例](../../internal/service/concurrent_completion_test.go)各用 200 个独立的 SQLite 数据库。每次先让 A、B 占满集群，C 排队，然后让两个请求同时结束 A。

| 验收例 | 预期 | 实测 | 测试没发现 |
|---|---|---|---|
| 1 · `TestConcurrentCompleteAndCancel` | 完成与取消只有一个生效，另一方收到带终态的冲突 | 基准追加第 1 轮日志为 `winners: complete=87 cancel=113`，共 200 次。胜者分布不设阈值 | 未见双重结束或 C 重复放行。分布不能证明调度公平性 |
| 2 · `TestConcurrentCompletions` | 两次完成只有一次改变状态，另一次返回无变化 | 每次 A 只有一条结束事件，C 在 node-a/0 放行一次 | 未见重复归还 |

## 植入缺陷实测

检出率按轮计算。同一轮有多个断言失败也只计一次。追加并发轮次与完整测试分开统计。

| 缺陷与植入方式 | 预期 | 实测 | 测试没发现 |
|---|---|---|---|
| [A 只删写锁](../../scripts/task-reliability/remove-lock.patch) · 删除服务的进程内写锁，其余不变 | 等价变异 | 符合预期。完整 0/1，并发 0/20，无效 0 轮 | 无失败测试，也未报告数据竞争 |
| [B 删锁加先读后写](../../scripts/task-reliability/read-before-write.patch) · 删锁后在独立读事务读取当前状态，再按该状态写入 | 输者收到内部错误 | 符合预期。两个并发用例均检出，完整 1/1，并发 20/20，无效 0 轮 | 未见重复归还或数据竞争报告 |
| [跳过重调度](../../scripts/task-reliability/skip-reschedule.patch) · 取消排队或运行任务写完终态后跳过调度，完成操作不变 | 完成规格验收例 2、6 和随机 I8 检出 | 检出符合预期，完整 1/1，无效 0 轮。并发与故障注入用例也失败 | 验收例 2 查询 C 时就报内部错误，未执行到放行断言。11 个失败种子中，5 个触发 I8，另 6 个先报内部错误 |
| [重复释放](../../scripts/task-reliability/double-release.patch) · 重复请求同一终态时按放行事件中的位置清空槽位，不核对现有归属。重写结束时间、追加结束事件、重新调度，返回已改变 | 重复请求改变状态，后继丢失槽位 | 符合预期，完整 1/1，无效 0 轮。除验收例 1、I2 和随机序列的状态不变断言外，并发完成、HTTP 和 I6 也检出 | HTTP 用例先在 `changed` 上失败，槽位丢失由服务层快照直接确认 |

### A 的等价性

[SQLite 存储](../../internal/store/sqlite.go)只打开一个连接。[写事务](../../internal/store/transaction.go)以 `BEGIN IMMEDIATE` 开始，取得写锁后，[结束操作](../../internal/service/completion.go)才读取任务状态。第一个请求提交后，第二个请求读到的已经是终态。因此在当前模拟模式的事务和连接配置下，A 仍按等价变异处理。这个判断依赖上述实现条件，不能仅凭 20 轮未检出推断写锁在其他配置下也可移除。

### B 的失败位置

完整测试中，两个用例各有 199/200 次失败。`TestConcurrentCompleteAndCancel` 报告 `*service.InternalError`，期望的是带胜者终态的状态冲突。`TestConcurrentCompletions` 收到“内部错误”，期望的是原任务和 `Changed=false`。

追加的 20 轮中，两个用例每轮都检出。按单次并发计，完成与取消有 3,999/4,000 次失败，两次完成有 3,997/4,000 次失败。如果后一个请求在前一个请求提交后才读取状态，就不会触发缺陷。

从[终态写入逻辑](../../internal/store/tasks.go)可以解释这一结果。两个请求可能先后读到同一个 RUNNING 状态。胜者提交后，输者仍按旧状态执行带 `WHERE id = ? AND status = ?` 的更新。影响 0 行时检查失败，操作在归还槽位之前返回错误。测试观测到的是服务返回值，未直接读取 SQL 影响行数。

### 跳过重调度的失败用例

以下失败均来自 `internal/service`。在可运行优先策略下，任务已经放得下却仍排队时，[服务查询](../../internal/service/query.go)无法为它推导排队原因，会返回“内部错误”。严格先来策略允许返回“被队头阻塞”，此时[独立检查](../../internal/service/servicetest/invariants.go)还能继续判断队头是否应当放行（I8）。

| 失败用例 | 实际报错或断言 |
|---|---|
| `TestCancelRunningTaskAdmitsWaitingTaskAtTheSameTime` | 取消 A 后查询 C 返回“内部错误” |
| `TestCancelQueueHead/strict-fifo` | E 仍为 QUEUED，应在 node-b/1 运行。I8 报告尚有 1 个空闲槽位 |
| `TestConcurrentCompleteAndCancel` | 200 次中 106 次在取消胜出后读取快照报“内部错误” |
| `TestEndTaskRollsBackAndCanRetry/cancel_running` | 组内未装触发器的对照操作就报“内部错误”，该组 6 个注入子用例尚未开始，不能算作 6 次检出 |
| `TestEndTaskRollsBackAndCanRetry/cancel_queue_head` | 对照操作及 `set_CANCELED`、`insert_CANCELED_event` 的重试都触发 I8。另三个子用例 `set_RUNNING`、`assign_slot`、`insert_ADMITTED_event` 因未执行放行而未命中触发器，取消意外成功 |
| `TestRandomizedTaskInvariants/seed=N` | 20 个种子中 11 个失败，按下表区分 |

| N | 随机序列的首个错误 |
|---|---|
| 2、4 | `I8: task-12 is queued but fits (6 free)` |
| 9 | `I8: task-15 is queued but fits (3 free)` |
| 10 | `I8: task-16 is queued but fits (3 free)` |
| 16 | `I8: task-19 is queued but fits (5 free)` |
| 5、11、14、15、18、20 | `restart_test.go:92: 内部错误`，检查不变量时读取任务列表失败 |

### 重复释放的失败用例

在 AC-05 的服务快照中，重复完成 A 之前，C 占用 node-a/0，全局空闲 3 个。重复完成之后，node-a/0 被清空，全局空闲变为 4 个。C 仍处于 RUNNING，却没有槽位。

| 测试包 | 失败用例 | 实际报错或断言 |
|---|---|---|
| service | `TestCompleteReleasesSlotsAndAdmitsWaitingTask` | 返回已改变，快照改变。I6 报告 A 有两次 COMPLETED，I2 报告 `C requests 1, placement <nil>` |
| service | `TestCancelAfterCompletionReleasesSlotsOnlyOnce` | 重复取消 C 改变快照，I6 报告两次 CANCELED |
| service | `TestConcurrentCompletions` | 200 次均出现两个请求都返回已改变，另有 I6 和 I2 报错 |
| service | `TestRandomizedTaskInvariants/seed=N`，N 为 1、2、3、6–20 | 18 个种子均报 `repeat request … want unchanged task`、`state changed` 和 I6 重复结束事件。2、6、9、10、18、19、20 还触发 I2，运行中任务缺少部分或全部槽位。2、10 另报 I2/I3 |
| httpapi | `TestRepeatCompleteAndCancelReleaseSlotsOnlyOnce` | 重复完成返回 200，`changed=true`，期望为 false |
| httpapi | `TestTaskChangesKeepWaitSecondsAtAdmissionOrEnd` 的 `cancel_from_QUEUED`、`cancel_from_RUNNING`、`complete_from_RUNNING` | 三种重试均意外返回 `changed=true`，包括从未占用槽位的排队任务 |

## 验收例 9 · 非默认拓扑

[TestNonDefaultTopologyTaskLifecycle](../../internal/httpapi/cluster_test.go) 通过真实 HTTP 路由检查 `gpu-1:8,gpu-2:3,gpu-3:1`。以下三张图来自[工单 06 的 Chromium 手工检查](../../.scratch/task-reliability/issues/06-non-default-topology-check.md#comments)，使用同一拓扑。

1. J9 申请 9 个 GPU，HTTP 返回 400。页面显示单节点上限为 8，任务表为空。

   ![J9 超限，三个节点共 12 个空闲槽位](task-reliability/limit.png)

2. J8、J3、J1 分别占满 gpu-1、gpu-2、gpu-3。总容量 12，全局空闲 0 个。K 申请 2 个，因总量不足排队。

   ![三个节点分别占用 8、3、1 个槽位，K 排队](task-reliability/queued.png)

3. 完成 J3 后，K 自动放行。任务表和节点占用显示 K 正在 gpu-2 的槽位 0–1 运行，全局空闲 1 个。表单下方的“已排队”是提交 K 时的回执。

   ![J3 已完成，K 占用 gpu-2 的前两个槽位，队列为空](task-reliability/admitted.png)

## 验收例 11 · 默认拓扑的资源碎片

[TestCompletionsLeaveFreeGPUsFragmentedAcrossNodes](../../internal/httpapi/completion_test.go) 复现了[需求基线 §4.1](../requirements.md#41-模拟平台) 的独立示例。从全新默认拓扑 `node-a:4,node-b:2` 依次提交 T1、T2、T3，各申请 2 个 GPU。完成 T1、T2 后，两个节点各空闲 2 个。此时申请 4 个的 X 经 HTTP 返回 `QUEUED`，原因为 `FRAGMENTED`（资源碎片），全局空闲 4 个，单节点最多空闲 2 个。

可单独复跑这两个 HTTP 用例。

```sh
go test -race -count=1 -v ./internal/httpapi -run '^Test(NonDefaultTopologyTaskLifecycle|CompletionsLeaveFreeGPUsFragmentedAcrossNodes)$'
```

## 未验证项

- 重启用例正常关闭并重开同一数据库，未验证进程强杀和断电持久性。
- 每条随机序列的初始拓扑随机，序列内拓扑固定。扩缩容和改名由验收例 5–8 的指定场景覆盖。
- 并发测试只覆盖服务层的完成和取消。并发提交、HTTP 和页面层的并发行为、轮询与写入并发时的读延迟均未验证。
