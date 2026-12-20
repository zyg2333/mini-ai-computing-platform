# 05: 结果回写

**What to build:** Job 成功后，任务自动变为已完成；Job 失败（包括一直 Pending、到达截止时间的 `DeadlineExceeded`）后，任务变为**失败**，页面显示“失败”及原因。终态写入、额度**归还**和重新调度在同一事务内完成，排队任务随即得到放行。事务提交后，平台才移除删除保护，Job 保留到 TTL 到期后由集群删除。每项任务只有一条结束事件，额度只归还一次；终态之后迟到的 Pod 观测会补录执行信息，但不改变结局。

**Blocked by:** 04

**Status:** ready-for-agent

规格：`.scratch/k8s-dispatch/spec.md`（状态与转换中的终态各行，包括迟到 Pod 观测的补录；结果回写；观测的持久化与事件中的结束事件和 `released`；API 契约中的结束事件；控制台中的失败显示；验收例 18、25，12 中终态后放行的部分，14 中失败显示的部分，20 中终态的部分，21 中误回写的部分，22 中结束事件的部分，16；用户故事 31–36、55–57）

- [ ] 只按 Job 的 `Complete=True` 和 `Failed=True` 判定终态，不按中间条件；失败原因原样保存为字符串
- [ ] 终态、结束事件、额度归还和重新调度在同一事务内完成；首次终态加入调度触发点
- [ ] 事务提交后才返回“移除删除保护”动作：用 JSON Patch 先 `test` UID、归属标签和目标 finalizer 的位置，再 `remove`（参考 06 实验脚本中的校验写法，不使用门禁的移除函数）；遇到 404 按成功处理；其他错误交给队列重试，终态不变
- [ ] 终态后的 Job 按状态表处理：COMPLETED/FAILED 且 Job 仍带删除保护时，移除保护；已无保护时不做任何操作，等待 TTL；身份或 UID 不符时不修改对象，记录异常。已取消任务的迟到 Job 由票 06 处理
- [ ] 终态任务收到属于已记录 UID 的迟到 Pod 观测时，幂等补录执行信息；尚无“Pod 开始运行”事件且容器带启动时间时补写该事件。不改状态、不归还额度、不调度
- [ ] API：结束事件新增失败；`released` 在 K 模式下为执行轮次和归还的 GPU 额度，模拟模式不变；任务视图的 `execution` 带上失败原因
- [ ] 控制台：K 模式下 FAILED 显示为“失败”，详情显示失败原因；结束事件按额度显示归还量
- [ ] K 模式不变量检查扩展到结束任务：每个结束的任务恰有一条结束事件，已放行额度在每次终态后仍等于 RUNNING 和 CANCELING 任务的申请量之和
- [ ] 测试：
  - 验收例 18：写入 COMPLETED 的事务被注入失败而回滚后，不发出移除删除保护的请求；重试成功后才发出
  - 验收例 20 的后半部分：缓存命中认领后，Job 已带 `Complete=True`，同一次同步记为 COMPLETED，只有一条结束事件
  - 验收例 21 的误回写部分：已记录 Job A 的 UID，标签相符但 UID 不同的 Job B 带 `Complete=True` 时，不回写终态、不归还额度
  - 验收例 22 的结束事件形态（HTTP 契约）
  - 验收例 25：短任务先回写终态、后观测到已终止的 Pod，执行信息被补录，没有第二条结束事件，额度不变
  - 终态后 Job 的四种情况各一行
  - 只有 `FailureTarget` 或 `SuccessCriteriaMet` 条件时不进入终态
  - 移除删除保护失败（非 404）时任务保持终态，队列重试后移除成功，额度不重复归还
  - 验收例 12 的最后一步：A 进入终态后，在同一事务内归还额度并放行 C，提交后 B、C 合计占用 6，剩余额度为 0
  - 组件测试：FAILED 显示为“失败”，详情显示失败原因
- [ ] 开发者用预览开关在 kind 上自测一次成功回写和一次截止时间失败（相当于验收例 5、6），使用独立的临时数据库，结束时确认没有残留的平台 Job 和 Pod，命令和观察记在 Comments（不作为正式证据）
- [ ] `make check`、`make smoke`、`make e2e` 通过；README 中 K 模式的状态按功能语言更新
- [ ] 审查发现按 `agent-prompts.md` 第 6 节追加到本票 Comments，逐条写明实现者和发现者（A、B、C）

## Comments

- 来自 01：`k8s.ReleaseHold` 仅清理正在删除的门禁夹具，使用 Update 移除 `gate-hold`。平台须先提交终态，再用带 UID、归属标签和目标位置校验的 JSON Patch 移除 `result-sync`，无需等到 Job 开始删除。
- 来自 03：放行事件已用 `TaskQuota`（`round`、`gpus`），结束事件的 `released` 复用该形态。`Tx.AdmittedGPUs` 在事务内汇总 RUNNING 和 CANCELING。首次终态须在同一事务调用 `schedule`，提交成功后使 `scheduled` 对应本轮 `observed`，回滚保留上次已提交的队列解释。补齐验收例 12 的结束后放行、22 的结束事件，并扩展 `servicetest.CheckQuotaInvariants` 核对每项终态只有一条结束事件。`failure_reason` 列已建。
- 来自 04：在 `observeJob` 和 `domain.ObservedJob` 补充 Job 条件与删除保护信息。缓存认领和创建回报均经过 `Service.SyncTask`，记录 UID 后应在同一次同步中继续判断终态，并处理回报返回的锁外动作。终态分支需允许已记录 UID 的迟到 Pod 进入 `recordPods`，保留当前阶段与首次启动事件分开选取的规则。扩展 `TestObserverRecoversClaimFromCacheWithoutAnotherCreate` 验证已有 Complete 的情形。放行入队已由 `scheduleQuota` 注册 `Tx.AfterCommit`，勿重复入队。执行契约、读取和详情已有 `failureReason`，仍须写入失败原因并验证失败展示。
