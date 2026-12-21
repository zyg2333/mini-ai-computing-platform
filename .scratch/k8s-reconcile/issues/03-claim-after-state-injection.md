# 03: 数据库状态注入的同名认领实测

**What to build:** 评审人能在 kind 上看到平台在“Job 已创建、UID 尚未记录”时重启后，认领集群中原来的 Job，而不是再创建一个。重启实测入口在 S2 段之前多一段 S1 段：平台停机后用一个事务把任务的数据库状态回退到“创建后、回写前”，重启后在 Job 结束前就记录原 UID，之后任务正常结束。证据写明这是数据库状态注入，不是在真实的崩溃时刻停机。

**Blocked by:** 02

**Status:** ready-for-agent

规格：`.scratch/k8s-reconcile/spec.md`（重启后的收敛规则中的 S1；kind 重启实测的“S1 段”；文档同步中随票 03 完成的部分；验收例 9、11；待实测项 4；用户故事 9–11）

- [ ] S1 段放在 S2 段之前：提交 C（申请 2），Pod Running 后对平台发送 SIGKILL。用 Node.js 内置的 SQLite 模块在一个事务内把 C 的 Job UID、Pod 阶段、Pod 节点和观测时间写为 SQL `NULL`，并删除 C 的“Job 已创建”和“Pod 开始运行”事件。每条语句都核对影响行数，注入前后各保存一份快照
- [ ] 在 Job 结束前立即用同一个数据库重启，并在 Job 结束前取一份 C 的 HTTP 详情快照。重启时 C 的 Job 若已带终态条件，这一轮记为证据不足。等 C 结束后再开始 S2 段
- [ ] 验收例 9 的判据：
  - 注入快照显示影响行数符合预期，注入后 C 为 RUNNING、没有 UID 和 Pod 观测，只有提交和放行事件；不符合时本轮无效
  - 重启后取得 C 为 RUNNING、`execution.jobUid` 等于停机前独立监听看到的原 UID、恰有一条“Job 已创建”事件的详情快照后，立即直接查询该名称的 Job，确认 UID 相同且仍无终态条件。终态条件只增不减，所以快照取得时 Job 也尚未结束。直接查询已有终态条件时，记为证据不足
  - 新增的“Job 已创建”事件带原 UID；独立监听中该名称只有一次 ADDED
  - C 之后正常变为已完成。最终详情中恰有一条“Job 已创建”事件，UID 等于原 UID；恰有一条结束事件，`details.released` 为第 1 轮的 2 GPU
- [ ] S2 段的判据和结果不受新增段落影响
- [ ] 证据文档增加待实测项 4 的结果，写明这是数据库状态注入；README、证据文档、架构 §6 最后一段、`docs/k8s-design.md` 第 4 问证据行中“平台同名认领只有客户端测试”的说法改为引用本次集群证据。REQ-021 的状态不变
- [ ] `make check`、`make smoke`、`make e2e` 通过，模拟模式不变，默认 CI 不依赖集群
- [ ] 审查发现按 `agent-prompts.md` 第 6 节追加到本票 Comments，逐条写明实现者和发现者（A、B、C）

## Comments

- 来自 01：加入 S1 时为新的进程及快照分别命名，避免覆盖 S2 的 `initial`、`stopped`、`restart` 证据。Job、Pod 全程共用从空列表开始的独立监听，当前超时为 1200 秒，断流即失败。按任务 ID 分开核对 C 与 A、B，保留 S2 的 30 秒期限及反例重放。更新同名认领证据时同步核对 `docs/verification.md` 的 REQ-021 限制。

- 来自 02：同名认领的客户端对照是 `TestObserverRestartClaimsExistingJob`。加入 S1 状态注入实测后，同步更新 README 的“Kubernetes 执行模式的限制”、重启证据的“判定与证据边界”和 `docs/verification.md` 的 REQ-021 行。区分未在删除中的同名认领与 S1′，后者的恢复顺序仍只有客户端测试，人工 PATCH 未实测。
