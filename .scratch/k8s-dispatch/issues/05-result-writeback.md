# 05: 结果回写

**What to build:** Job 成功后，任务自动变为已完成；Job 失败（包括一直 Pending、到达截止时间的 `DeadlineExceeded`）后，任务变为**失败**，页面显示“失败”及原因。终态写入、额度**归还**和重新调度在同一事务内完成，排队任务随即得到放行。事务提交后，平台才移除删除保护，Job 保留到 TTL 到期后由集群删除。每项任务只有一条结束事件，额度只归还一次；终态之后迟到的 Pod 观测会补录执行信息，但不改变结局。

**Blocked by:** 04

**Status:** resolved

规格：`.scratch/k8s-dispatch/spec.md`（状态与转换中的终态各行，包括迟到 Pod 观测的补录；结果回写；观测的持久化与事件中的结束事件和 `released`；API 契约中的结束事件；控制台中的失败显示；验收例 18、25，12 中终态后放行的部分，14 中失败显示的部分，20 中终态的部分，21 中误回写的部分，22 中结束事件的部分，16；用户故事 31–36、55–57）

- [x] 只按 Job 的 `Complete=True` 和 `Failed=True` 判定终态，不按中间条件；失败原因原样保存为字符串
- [x] 终态、结束事件、额度归还和重新调度在同一事务内完成；首次终态加入调度触发点
- [x] 事务提交后才返回“移除删除保护”动作：用 JSON Patch 先 `test` UID、归属标签和目标 finalizer 的位置，再 `remove`（参考 06 实验脚本中的校验写法，不使用门禁的移除函数）；遇到 404 按成功处理；其他错误交给队列重试，终态不变
- [x] 终态后的 Job 按状态表处理：COMPLETED/FAILED 且 Job 仍带删除保护时，移除保护；已无保护时不做任何操作，等待 TTL；身份或 UID 不符时不修改对象，记录异常。已取消任务的迟到 Job 由票 06 处理
- [x] 终态任务收到属于已记录 UID 的迟到 Pod 观测时，幂等补录执行信息；尚无“Pod 开始运行”事件且容器带启动时间时补写该事件。不改状态、不归还额度、不调度
- [x] API：结束事件新增失败；`released` 在 K 模式下为执行轮次和归还的 GPU 额度，模拟模式不变；任务视图的 `execution` 带上失败原因
- [x] 控制台：K 模式下 FAILED 显示为“失败”，详情显示失败原因；结束事件按额度显示归还量
- [x] K 模式不变量检查扩展到结束任务：每个结束的任务恰有一条结束事件，已放行额度在每次终态后仍等于 RUNNING 和 CANCELING 任务的申请量之和
- [x] 测试：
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
- [x] 开发者用预览开关在 kind 上自测一次成功回写和一次截止时间失败（相当于验收例 5、6），使用独立的临时数据库，结束时确认没有残留的平台 Job 和 Pod，命令和观察记在 Comments（不作为正式证据）
- [x] `make check`、`make smoke`、`make e2e` 通过；README 中 K 模式的状态按功能语言更新
- [x] 审查发现按 `agent-prompts.md` 第 6 节追加到本票 Comments，逐条写明实现者和发现者（A、B、C）

## Comments

- 来自 01：`k8s.ReleaseHold` 仅清理正在删除的门禁夹具，使用 Update 移除 `gate-hold`。平台须先提交终态，再用带 UID、归属标签和目标位置校验的 JSON Patch 移除 `result-sync`，无需等到 Job 开始删除。
- 来自 03：放行事件已用 `TaskQuota`（`round`、`gpus`），结束事件的 `released` 复用该形态。`Tx.AdmittedGPUs` 在事务内汇总 RUNNING 和 CANCELING。首次终态须在同一事务调用 `schedule`，提交成功后使 `scheduled` 对应本轮 `observed`，回滚保留上次已提交的队列解释。补齐验收例 12 的结束后放行、22 的结束事件，并扩展 `servicetest.CheckQuotaInvariants` 核对每项终态只有一条结束事件。`failure_reason` 列已建。
- 来自 04：在 `observeJob` 和 `domain.ObservedJob` 补充 Job 条件与删除保护信息。缓存认领和创建回报均经过 `Service.SyncTask`，记录 UID 后应在同一次同步中继续判断终态，并处理回报返回的锁外动作。终态分支需允许已记录 UID 的迟到 Pod 进入 `recordPods`，保留当前阶段与首次启动事件分开选取的规则。扩展 `TestObserverRecoversClaimFromCacheWithoutAnotherCreate` 验证已有 Complete 的情形。放行入队已由 `scheduleQuota` 注册 `Tx.AfterCommit`，勿重复入队。执行契约、读取和详情已有 `failureReason`，仍须写入失败原因并验证失败展示。

### 验证结果

- 实现者 A。验收例 12、14、16、18、20、21、22、25 的本票部分通过。真实 SQLite 在写入 COMPLETED 和放行 C 时分别注入故障。回滚时没有移除保护的请求，也没有后继任务入队。重试后 B、C 合计占用 6，剩余 0。缓存认领和 AlreadyExists 后直接读取都能在认领时处理已有终态。
- 503 触发队列重试，404 视为成功。已结束任务重启后只解除匹配的保护，已无保护时等待 TTL，归属和 UID 冲突均只告警。迟到 Pod 按控制器 UID 补录，启动事件按写入顺序排在结束事件后，保留容器启动时间。用未提交成功的容量变化验证补录不会重新调度。
- 失败原因在任务视图用 `execution.failureReason`，失败事件用 `details.reason`。原因为空串时仍按空串返回，控制台显示“—”。模拟模式的槽位归还和排队取消的 null 通过原契约测试。
- 审查修复前后 `make check`、`make smoke`、`make e2e` 均通过，含 Go 竞态检查、109 个前端用例、24 个脚本用例、契约生成核对、Chromium 模拟任务生命周期。未设置预览开关时 K 模式仍拒绝启动。另以 `GOARCH=386` 验证结束事件、int64 申请量、额度恢复和迟到 Pod。四个可靠性实验补丁的 `git apply --check` 均通过。

### kind 开发自测（验收例 5、6，不作为正式证据）

2026-12-20 在实现版本上使用独立临时空库和临时 kubeconfig。以下时间均为 UTC。审查后的告警修复与共用判断逻辑用离线回归复验，未重跑 kind。

```bash
make smoke
work=$(mktemp -d)
export KUBECONFIG="$work/kubeconfig"
kind get clusters  # 确认没有 mini-ai-gate
kubectl config set current-context kind-mini-ai-gate
scripts/kind/up.sh
scripts/kind/setup-gpu.sh
scripts/kind/verify.sh
kubectl --context kind-mini-ai-gate -n mini-ai-gate get jobs,pods --show-labels
MINI_AI_K8S_PREVIEW=1 .local/bin/platform --mode=k8s --kube-context=kind-mini-ai-gate --namespace=mini-ai-gate --run-seconds=60 --db="$work/platform.db" --web-dir=web/dist --addr=127.0.0.1:0 --log-level=info
```

- 开始前命名空间为空，两工作节点 Ready，模拟 GPU 分别为 4、2。以下请求用 Node 的 `fetch` 发往启动日志中的监听地址。用 `POST /api/tasks` 提交，按返回的 ID 每 500 毫秒读取 `GET /api/tasks/{id}`，等待终态最多 150 秒，核对 `GET /api/cluster`。用 `kubectl --context kind-mini-ai-gate -n mini-ai-gate get jobs,pods -o json` 核对执行对象、归属标签、UID、条件和删除保护。
- 成功任务提交 `{"name":"writeback-success","requestedGpus":2}`，ID 为 `1b5af539-b964-4445-baa1-f32abc3f90c3`。22:25:41 在 worker2 启动，运行中带 result-sync。容器 22:26:41 结束，22:26:44 出现 Complete，平台 22:26:44.045 记为 COMPLETED。仅一条结束事件，轮次 1，归还 2，剩余恢复为 6。22:26:44.466 仍能读取已解除保护的 Job。每 2 秒查询一次，22:31:42.789 仍在，300 秒 TTL 于 22:31:44 到期，22:31:44.980 已消失。
- 用 `kubectl --context kind-mini-ai-gate -n mini-ai-gate create -f deploy/kind/manifests/gpu-4.yaml -o json` 创建阻塞 Job，等待其 Pod 在 4 GPU 节点 Running。提交 A `{"name":"writeback-deadline","requestedGpus":4}`，再提交 B `{"name":"writeback-waiting","requestedGpus":3}`。A 的 Job 从 22:26:45 起算，239 次 API 采样均为 RUNNING、Pending、节点为空。Chromium 看到“已放行”“Pod Pending”，B 排队原因为总量不足，剩余 2。
- 22:28:45 出现 FailureTarget，22:28:46 出现 Failed。A 在 22:28:46.013 记为 FAILED，耗时 121.013 秒。详情和唯一的 FAILED 事件原因为 `DeadlineExceeded`。Chromium 显示“失败”“第 1 轮，归还 4 个 GPU 额度”。B 同一时刻放行，占用 3，剩余 3。核对本轮阻塞 Job `gpu-4-5btbh` 的 UID 后，用同一上下文执行 `kubectl delete --raw "/apis/batch/v1/namespaces/mini-ai-gate/jobs/$name" -f -`，输入带 `preconditions.uid` 的 Background DeleteOptions。B 在 22:28:49 启动，22:29:52.272 完成，一次归还 3，剩余 6。
- A、B 的 Job 均解除保护，分别于 22:33:46.762、22:34:54.272 观测到 TTL 清理完成。命名空间清空后再次读取三项详情，与清理前一致。向平台发送 SIGTERM，退出码 0。再次执行上面的 `get jobs,pods --show-labels` 确认无残留，`scripts/kind/verify.sh` 复核节点 Ready 和 4+2 可分配量。执行 `scripts/kind/clean.sh` 删除本轮集群，原有 `kind` 集群保留，临时库与临时配置已清理。

### Standards（内部规范审查）

未发现明确违反项目规范的问题，四条维护性建议均已采纳。

- 实现者 A，发现者 A。回滚测试手写触发器，未证明首次失败来自指定写入。现共用 `servicetest.WithWriteFailure`，核对 worker 日志中的故障标记，复验提交前没有 Patch。
- 实现者 A，发现者 A。门禁只读对账和平台回写各自遍历条件，匹配顺序不一致。现共用 `terminalCondition`，只选择第一个为 True 的 Complete 或 Failed，分别映射各自的状态。门禁与平台测试通过。
- 实现者 A，发现者 A。归属核对和补丁分别列举三个标签键，现共用 `ownershipLabels`。补丁测试仍用独立字面量核对各路径。
- 实现者 A，发现者 A。两处补丁检查只校验首个请求。现统一检查直接认领、事务回滚重试和集群错误重试中的每个补丁。核对 UID、标签和 finalizer 位置，保留其他 finalizer。回滚和重试测试在竞态检查下连续通过 10 轮。

### Spec（内部规格审查）

- 实现者 A，发现者 A。终态任务不参与周期扫描，原来按标签入队会漏报同名 Job 的 task-id 缺失或误指另一任务。fake clientset 中两种情况均复现没有告警。现优先按确定性 Job 名称定位任务，worker 仍校验归属及 UID。复验均记录原任务告警，任务和集群对象未改动。
- 实现者 A，发现者 A。替代 Job 和中间条件用例的夹具未带删除保护，无法排除错误的移除动作。已补上 result-sync，复验任务保持 RUNNING 且没有修改请求。以上两组用例在竞态检查下连续通过 10 轮。

本次内部审查由 A 完成，B、C 未参与。

### 后续工单

- 留给 06：`SyncTask` 已处理缓存观测和创建回报的 `RemoveProtection`，两条路径都在 `Observer.syncTask` 执行锁外动作。请在同一出口接入取消删除，先带 UID 前置条件 Foreground 删除，再用 `removeProtection` 做带校验的 JSON Patch。Job 名称只用于定位任务，仍须核对三个归属标签与已记录 UID。保留终态迟到 Pod 的补录，在 CANCELED 分支接入迟到 Job 清理。`RecordJobResult` 只处理 RUNNING 的成功和失败，取消须在确认集群清空后从 CANCELING 结束，事件复用 `round`、`gpus`，排队取消继续为 null。将 `TestKubernetesCompleteRejectsEveryExistingStatusBeforeConflicts` 中临时写入的 CANCELING 改为真实取消请求。
- 留给 07：正式证据请独立采集。核对 `execution.failureReason` 与 FAILED 事件的 `details.reason` 均等于 Job 的 Failed 条件的 reason，按 `details.released.round` 和 `details.released.gpus` 核对归还。结束事件之后可能补入 POD_STARTED，须按事件类型计数。截止时间从 Job 的 `status.startTime` 起算，区别 FailureTarget 和 Failed，并核对 A 的 `endedAt` 与 B 的 `admittedAt`。成功 Job 从完成时刻核对 300 秒 TTL。05 的预览自测不作为正式证据。

### 外部审查与复核

沿用 04 的记法，A 为原实现者，B 代表用户转交的独立审查。

- 实现者 A，发现者 B（P3）。用 fake clientset 和真实 SQLite 连续 3 次复现同秒创建的替代 Pod 已成功，详情却仍为旧节点的 Pending。仅让成功 Pod 的名称排在前面，首次补录就正确，但从缓存移除它后又退回旧节点。现对 COMPLETED 任务优先选已记录 Job UID 下的成功 Pod，缓存只剩旧 Pod 时保留成功快照。启动事件仍独立取最早可见的启动时间，运行中任务的排序规则不变。
- 实现者 A，发现者 A（P3 的同批观测）。成功条件和多个 Pod 同一次同步到达时，原先按 RUNNING 选取快照，复现了任务已完成而阶段仍为 Failed。现先在内存中确定本次状态，再选快照。复验排除了其他 Job 的成功 Pod，详情显示替代节点，启动事件保留首次启动的节点。
- 实现者 A，提出者 B（S1）。当前服务入口已过滤非法结果，但直接给 `Tx.RecordJobResult` 传入 CANCELED，复现了写入成功且追加 COMPLETED 事件。服务与存储现共用 `TaskStatus.IsJobResult`，仅接受 COMPLETED 和 FAILED。存储回归确认拒绝取消且没有新增事件。
- 实现者 A，提出者 B（S2）。加入回归后，`cachedDispatch` 的 7 处调用只有故障注入使用数据库路径。改为具名夹具，调用方按需使用字段。
- 实现者 A，提出者 B（S3）。归属冲突、终态任务标签冲突和终态条件测试共 3 处只允许 list 和 watch，已共用 `requireOnlyListWatch`。允许直接读取或只禁止补丁的用例保留各自断言。

12 个定向用例在竞态检查下连续通过 10 轮。`make check`、`make smoke`、`make e2e` 和四个可靠性实验补丁的 `git apply --check` 通过。本轮未重跑 kind。
