# 04: 队列与放置策略、启动调度、换策略重启

**What to build:** 运维人员可以在启动时选择队列规则（`runnable-first` 或 `strict-fifo`）和放置规则（`best-fit` 或 `first-fit`）。在 `strict-fifo` 下，队头放不下时后面的任务都等待；本身放得下却排在队头之后的任务，排队原因为**被队头阻塞**。每次启动都会按当前策略执行一轮调度：同一个数据库换策略重启后，排队任务按新规则重新判定，已放行的任务不受影响。

**Blocked by:** 02: 提交任务并按 Best Fit 放行（AC-01 至 AC-03）

**Status:** resolved

规格：`.scratch/task-lifecycle-admission/spec.md`（启动参数中的策略和启动调度、调度器；测试接缝 1、2；验收例 2 的 First Fit 部分、4 的 `strict-fifo` 部分、8 的重启部分、11）

- [x] `--queue-policy` 可取 `runnable-first`（默认值）和 `strict-fifo`，`--placement` 可取 `best-fit`（默认值）和 `first-fit`。非法取值在打开数据库之前就被拒绝，不创建数据库文件。策略不存入数据库，启动摘要日志中写明当前策略
- [x] 队列规则支持 `strict-fifo`：遇到第一个放不下的任务就停止放行
- [x] 容量模型支持 First Fit：按节点名字节序选择第一个放得下的节点，在该节点内仍取编号最小的空闲槽位
- [x] 排队原因补上第三种：本身放得下、但没有被放行的任务，原因为被队头阻塞。资源方面的原因优先判定
- [x] 启动调度在拓扑和执行模式核对通过后、监听端口之前执行，沿用提交的写入纪律：持写锁，在同一事务中写入状态、槽位归属和“放行”事件。任何一步失败都整笔回滚，启动失败
- [x] 测试（接缝 2）：两个策略参数的非法取值都被拒绝，且不创建数据库文件
- [x] 测试（接缝 1，“重启”指在同一个数据库文件上重新构建服务）：
  - 验收例 2 的 First Fit 部分；验收例 4 的 `strict-fifo` 部分（与 02 相同的输入下，E 排队、原因为被队头阻塞，再提交 F（4 个），F 的原因为总量不足）
  - 验收例 8 的重启部分：重启后 X 仍排在 Y 前面
  - 验收例 11 的三种情形：正向切换；反向切换，即在 `strict-fifo` 下提交 P、R、E、F，注入的 ID 让 F 的 ID 按字典序排在 E 前面，改用 `runnable-first` 重启后，E 放到 node-a 的槽位 3，F 放到 node-b 的槽位 0，R 的原因变为总量不足，全局空闲 1 个；以相同配置再重启一次，没有新增事件（I7）
- [x] 测试（跨接缝，验证实际启动参数确实传到了服务）：在默认拓扑、`strict-fifo + first-fit` 下，依次提交 P（1 个）、R（4 个）、E（2 个），此时 P 占 node-a 的槽位 0，R、E 排队。然后以三组实际启动参数分别调用 `run` 重启，再在同一个数据库上，用相同策略构建服务读取结果：
  - `strict-fifo + first-fit`：E 仍然排队
  - `runnable-first + first-fit`：E 放到 node-a 的槽位 1–2
  - `runnable-first + best-fit`：E 放到 node-b 的槽位 0–1
  - 启动调度在监听端口之前完成，因此可以沿用 `TestRunReturnsListenErrorForOccupiedPort` 的做法：让 `run` 在启动调度之后因端口被占用而返回
- [x] 每个改变状态的用例结束后，都执行 02 中的不变量检查；I8 的检查范围随当前策略而定
- [x] 手工启动或冒烟测试时确认启动摘要日志中有当前策略，结果写进票据的 Comments

## Comments

- 手工启动平台，默认配置的 `platform started` 摘要包含 `queue-policy=runnable-first placement=best-fit`。使用同一数据库加上 `--queue-policy=strict-fifo --placement=first-fit` 重启，摘要变为 `queue-policy=strict-fifo placement=first-fit`。
- 本地 `make check` 和 `scripts/smoke.sh` 均通过。可运行 `go test -race ./internal/service ./cmd/platform` 复现策略切换、同配置重启和端口占用时的启动调度检查。
