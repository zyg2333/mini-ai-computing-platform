# 05: 同配置重启与随机不变量

**What to build:** 开发者和评审人能确信：同配置重启不改变任何事实，也不凭空产生放行；在任意提交、完成、取消、重启和换策略的组合下，不变量始终成立，被拒绝或无变化的操作没有副作用。随机测试失败时给出种子和完整操作序列，可以复现并手工缩小反例。本票原则上只新增验证。若发现缺陷，保留可复现的失败用例；属于本规格重启路径的缺陷随相关实现修复，其他生产行为的缺陷另立修复票。

**Blocked by:** None (can start immediately)

**Status:** resolved

规格：`.scratch/task-reliability/spec.md`（好测试的标准；验收例 4、10；用户故事 24–26、30–33）

- [x] “重启”指关闭存储、用同一文件重新打开，再构造新的服务并恢复启动，不使用进程级的强杀
- [x] 验收例 4：依次提交 A（4 个）、B（2 个）、C（1 个），完成 A，C 放行。用同一拓扑和策略重启。任务列表（含全部时间字段）、节点占用和全部任务的事件与重启前逐字相同（I7）
- [x] 随机序列：约 20 个固定种子，每个种子生成一个随机的初始拓扑和一段操作序列，序列中拓扑不变。操作包括：
  - 提交：多数合法，也包括申请 0 个和超过上限
  - 完成和取消：对象包括运行中、排队中、已是终态和不存在的任务
  - 同拓扑重启
  - 换策略重启：在两种队列规则与两种放置规则之间切换
- [x] 每一步之后核对 I1–I6 和 I8（I8 按当前队列规则）。被拒绝、无变化、冲突和不存在的操作，以及同配置重启（I7），额外断言状态不变。换策略重启允许新增放行，不按 I7 判定
- [x] 失败时打印种子和完整操作序列。可以通过环境变量指定加跑的种子数量，默认数量在 CI 中稳定运行
- [x] 使用标准库的可设种子伪随机数生成器，不引入属性测试库

## Comments

- 来自 02：同配置重启和无副作用操作前，可用 `servicetest.ReadSnapshot(t, svc)` 读取任务列表、节点占用和全部事件，之后用 `requireUnchanged(t, svc, before)` 比较。每步仍需按当前队列策略调用 `servicetest.CheckInvariants`。
- 运行 `go test -race -count=1 ./internal/service -run '^Test(SameConfigRestartPreservesCompletedAndRunningTasks|RandomizedTaskInvariants)$'` 复现验收例 4 和 10。随机测试默认使用种子 1–20，每个种子执行 50 步。失败时输出初始拓扑、策略和截至失败步骤的完整操作序列。
- 设置 `TASK_RELIABILITY_EXTRA_SEEDS=100` 可将范围扩展到种子 1–120，本次已全部通过。单独复现种子 25 可运行 `TASK_RELIABILITY_EXTRA_SEEDS=5 go test -count=1 -v ./internal/service -run '^TestRandomizedTaskInvariants$/^seed=25$'`。
- 留给 07：基准与植入缺陷时均使用默认 20 个种子，保持 `TASK_RELIABILITY_EXTRA_SEEDS` 未设置。植入“跳过重调度”和“重复释放”后，分别核对随机序列中的 I8 和重复请求后的状态不变断言。记录实际失败的 `TestRandomizedTaskInvariants/seed=N` 子用例和报错，保留规格中的预期。
- 加跑的种子失败时，可在仓库根目录执行日志中的 `replay` 命令。用 `-v` 确认输出包含 `=== RUN   TestRandomizedTaskInvariants/seed=N`。如果只看到 `[no tests to run]`，说明没有运行目标种子，请检查种子范围和筛选条件。
