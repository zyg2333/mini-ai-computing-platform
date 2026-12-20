# 06: 取消

**What to build:** 用户取消排队中的任务时，立即得到 200 和已取消。取消已放行的任务时，得到 202 和**取消中**，页面显示“取消中”并禁用“取消”按钮，任务仍占着**额度**。平台随后删除 Job：用 Foreground 方式，删除请求带 UID 前置条件，再移除删除保护；然后绕过缓存直接列举，确认 Job 和 Pod 都已消失、本进程也没有未返回的创建请求，才把任务记为已取消并归还额度。重复取消返回 202 或 200，不会出错。取消与创建、取消与终态回写竞争时，结局都由先提交的决定确定，额度只归还一次。已取消的任务若又出现身份相符的 Job，会被删除。

**Blocked by:** 05

**Status:** ready-for-agent

规格：`.scratch/k8s-dispatch/spec.md`（状态与转换中的取消各行和 CANCELED 的迟到 Job；取消；派发与认领中回报 UID 时任务已取消中或已取消的处理；API 契约中的取消；控制台中的“取消中”和“取消”按钮；验收例 8、9、10、19、23、24，21 中误删除的部分，14 的取消中部分，16；用户故事 39–51、56）

- [ ] 取消 QUEUED 任务沿用现有写入顺序，返回 200；取消 RUNNING 任务时，在锁内写入 CANCELING 和“取消请求”事件，保留额度，返回 202，提交后入队；CANCELING 时再取消返回 202 且 `changed=false`；CANCELED 时再取消返回 200 且 `changed=false`；COMPLETED 或 FAILED 时返回 409 `STATE_CONFLICT`
- [ ] 取消中的处理：缓存中仍有 Job 时，先核对名称、三个归属标签和已记录的 UID（尚未记录 UID 时先认领），再以 Foreground 方式删除，删除请求带 `preconditions.uid`，然后移除删除保护；同名对象身份不符或 UID 不同时不删除，记日志后重试；遇到 404 按成功处理
- [ ] 缓存中已经没有 Job 和 Pod 时，返回“直接列举”动作，按任务 ID 和托管者标签直接 List Job 和 Pod；两者都为空，并且没有未返回的创建请求时，在锁内确认仍是 CANCELING，再写入 CANCELED 和结束事件、归还额度并重新调度。列举仍有对象时回到删除；列举出错时不认为对象已消失，退避重试
- [ ] 进入 CANCELING 后，观测到的 Job 成功或失败都不改变结局
- [ ] 回报 UID 时，任务为 CANCELING：记录 UID 并返回删除动作；任务为 CANCELED：以该 UID 为前置条件删除迟到的 Job 并移除删除保护，记录日志，不动额度。任务已是 CANCELED、informer 才首次观测到身份相符的 Job 时，做同样的处理
- [ ] API：新增“取消请求”事件；已放行任务的 CANCELED 结束事件按 K 模式形态记录执行轮次和归还的额度，从排队中取消时 `released` 仍为 null。取消接口按结果返回 200 或 202，202 时任务的 `endedAt` 为 null，处理函数不得假设结束时间存在；契约和路由测试同步
- [ ] 控制台：CANCELING 显示为“取消中”，“取消”按钮禁用；取消得到 202 时提示“已接受取消，正在清理集群对象”，得到 200 时沿用现有提示
- [ ] 测试：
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
- [ ] 开发者用预览开关在 kind 上自测一次取消（相当于验收例 7），使用独立的临时数据库，结束时确认没有残留的平台 Job 和 Pod，命令和观察记在 Comments（不作为正式证据）
- [ ] `make check`、`make smoke`、`make e2e` 通过；README 中 K 模式的状态按功能语言更新
- [ ] 审查发现按 `agent-prompts.md` 第 6 节追加到本票 Comments，逐条写明实现者和发现者（A、B、C）

## Comments

- 来自 01：068 说明 Pod 进入终态后 GPU 即可被重新调度。取消仍要在缓存清空后按任务 ID 和托管者直接列举 Job 与 Pod，二者均为空且无未返回的创建请求，才可在锁内复核状态并完成取消。门禁 `Reconcile` 将空列表归为 Unknown，仅用于只读分类。
- 来自 03：`service.endTask` 当前只允许 K 模式排队任务同步取消，RUNNING 由转换表拒绝直接转 CANCELED，CANCELING 有临时冲突分支。接入异步取消时替换这两处处理，保留额度直到确认清理完成。`httpapi.changeTask` 目前解引用 `EndedAt`，202 必须允许为空。排队取消仍为 200、`released` 为 null，清理完成后用 `TaskQuota` 归还。控制台补齐取消中按钮及 202 反馈。修改终态读取后核对 `scripts/task-reliability/` 中各补丁仍可应用。
- 来自 04：创建或直接读取后的第二次 `SyncTask` 当前只检查错误。接入取消时还要执行它返回的删除动作。CANCELING 已可记录迟到的 UID，CANCELED 目前会提前返回，需补齐迟到 Job 清理。取消意图提交后可用 `Tx.AfterCommit` 通知队列，回调仅入队。取消确认仍需绕过缓存直接列举。HTTP 入口现为 `handler.changeTask`，返回 202 时避免解引用空的 `EndedAt`。
- 来自 05：`SyncTask` 已处理缓存观测和创建回报的 `RemoveProtection`，两条路径都在 `Observer.syncTask` 执行锁外动作。请在同一出口接入取消删除，先带 UID 前置条件 Foreground 删除，再用 `removeProtection` 做带校验的 JSON Patch。Job 名称只用于定位任务，仍须核对三个归属标签与已记录 UID。保留终态迟到 Pod 的补录，在 CANCELED 分支接入迟到 Job 清理。`RecordJobResult` 只处理 RUNNING 的成功和失败，取消须在确认集群清空后从 CANCELING 结束，事件复用 `round`、`gpus`，排队取消继续为 null。将 `TestKubernetesCompleteRejectsEveryExistingStatusBeforeConflicts` 中临时写入的 CANCELING 改为真实取消请求。
