# 03: 并发完成与取消

**What to build:** 两个人同时对同一项运行中的**任务**点了“完成”和“取消”，或同时点了两次“完成”，平台只让一个**终态**生效，只**归还**一次，排队的后继任务恰好**放行**一次；输掉的请求得到状态冲突或无变化，并说明当前终态。本票用真正并发的测试证明这一点。本票原则上只新增验证。若发现缺陷，保留可复现的失败用例；属于本规格重启路径的缺陷随相关实现修复，其他生产行为的缺陷另立修复票。

**Blocked by:** None (can start immediately)

**Status:** resolved

规格：`.scratch/task-reliability/spec.md`（验收例 1、2；用户故事 17–20）

- [x] 测试位于任务服务接缝，每次用全新的真实临时 SQLite、确定的 ID 序列和时钟，两个 goroutine 越过同一道屏障后同时发出请求，在竞态检查下稳定运行
- [x] 验收例 1：依次提交 A（4 个）、B（2 个）、C（1 个），A 占 node-a 槽位 0–3，B 占 node-b 槽位 0–1，C 排队。同时完成和取消 A，重复 200 次。每次独立核对：
  - 恰有一个结果为已改变，另一个为状态冲突，冲突中的当前状态等于胜者的终态
  - A 的状态等于胜者的终态，A 恰有一条结束事件
  - C 在运行，占 node-a 槽位 0，恰有一条放行事件
  - 共享不变量检查（I1–I6、I8）通过
- [x] 验收例 2：前置同上，同时完成 A 两次，重复 200 次。每次一个已改变、一个无变化，A 恰有一条结束事件，C 恰有一条放行事件
- [x] 两种胜者各出现几次写入测试日志，供 07 的证据文档引用，不作断言
- [x] 两个用例可以通过测试名单独选中运行，供 07 的植入实验重复执行

## Comments

- 单独复现验收例 1 可运行 `go test -race -count=1 -v ./internal/service -run '^TestConcurrentCompleteAndCancel$'`，验收例 2 改用 `-run '^TestConcurrentCompletions$'`。本次两个用例各通过 200 次，验收例 1 的一轮日志为 `winners: complete=100 cancel=100`。
- 留给 07：基准和缺陷 A、B 每轮用 `go test -race -count=1 -v ./internal/service -run '^TestConcurrent(CompleteAndCancel|Completions)$'` 运行两个用例。证据文档从未打补丁的基准中选取验收例 1 一轮 200 次的胜者分布，不设比例阈值。
