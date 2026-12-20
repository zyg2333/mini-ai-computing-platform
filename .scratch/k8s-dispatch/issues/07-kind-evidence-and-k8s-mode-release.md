# 07: kind 证据、开放 K 模式与文档

**What to build:** 评审人按 README 就能在本地 kind 集群上用 `--mode=k8s` 启动平台，看到任务被派发、运行、成功或失败回写，以及取消的全过程。`docs/evidence/k8s-dispatch.md` 记录这四条路径的实测命令、观察和判定，并关联 REQ-021。开发用的预览开关被删除，K 模式正式放开。架构、Kubernetes 设计说明和 README 中所有“待验证”“会拒绝启动”的说法，都改为引用实测证据或如实标明未验证。

**Blocked by:** 06

**Status:** resolved

规格：`.scratch/k8s-dispatch/spec.md`（kind 实测的组织；待实测项 1–6；合入规则；文档同步中随票 07 完成的部分；Out of Scope 与留给后续阶段的事项中需要写入 README 已知局限的内容；验收例 2 的 kind 部分、4–7、15、16；用户故事 66–68）

- [x] kind 实测脚本放在 kind 实验脚本目录，沿用门禁和 06 的组织方式：运行编号、`run.log`、独立快照、离线核对。实测前断言命名空间内没有平台托管者标签的对象，结束后清理本轮对象并核对节点仍满足门禁条件 1。平台使用新的临时数据库，通过 HTTP 驱动，按可观察条件等待并记录超时
- [x] 验收例 2 的 kind 部分：在合格节点为 4 和 2 的集群上依次提交 4、2、1 GPU 的任务，前两项放行，第三项排队，原因为总量不足、剩余额度为 0
- [x] 验收例 4（派发）：最终执行标签为 Pod Running，详情有 UID 和节点名，事件历史有“Job 已创建”和“Pod 开始运行”；放行时间不晚于容器启动时间，按秒比较，允许同秒
- [x] 验收例 5（成功回写）：COMPLETED，只有一条结束事件，`released` 的执行轮次为 1、GPU 额度等于申请量；删除保护被移除后 Job 保留到 TTL（300 秒）才被删除；Pod 终止的时间不晚于 Job 出现 `Complete` 条件的时间
- [x] 验收例 6（失败回写）：用门禁的 4-GPU 阻塞清单（不在平台额度内）占满 4 GPU 节点；平台放行 4 GPU 的任务 A，A 的 Pod 稳定 Pending 期间，API 的 `status` 为 RUNNING（表示已放行）且 `execution` 中的 Pod 阶段为 Pending，页面显示“已放行”和“Pod Pending”（用浏览器手工观察并截图或记录，K 模式不做浏览器端到端测试）；3 GPU 的任务 B 排队；从 Job 的 `status.startTime` 起算，A 在 120 秒后、150 秒内以 `DeadlineExceeded` 进入 FAILED，记录实际用时，额度归还，B 被放行
- [x] 验收例 7（取消）：Pod Running 后记录额度汇总再发起取消，先得到 202 和 CANCELING；CANCELING 期间至少观察到一次额度仍被占用（已放行额度包含该任务）；分别记录 Job 消失、Pod 消失和平台进入 CANCELED 的观察时刻，CANCELED 不早于两者；之后再取消返回 200 且 `changed=false`；Job 和 Pod 在 30 秒内消失；只有一条结束事件，`released` 的执行轮次和额度正确，最终额度汇总恢复。未能观察到 CANCELING 中间状态时，在证据中如实记为缺口
- [x] 验收例 15：在最终代码上复跑门禁条件 3–5
- [x] 原始输出留在 `.local/reports/`；精选后写入 `docs/evidence/k8s-dispatch.md`，逐项写明待实测项 1–6 的判据和结果，以及未验证项（客户端超时后迟到的创建、外部删除、崩溃恢复，均属 09K；平台认领路径只有客户端测试）
- [x] 删除预览开关，`--mode=k8s` 正式放开；同步调整拒绝启动相关的测试
- [x] 文档：
  - 架构 §6 中“由平台持久化结果后再移除保护”和“确认失败后归还额度”改为引用实测证据
  - `docs/k8s-design.md` 第 4、5 问的证据行
  - README 和 `docs/guide.md` 写明 K 模式的启动方式和 kind 复跑入口，删除“会拒绝启动”的说法
  - README 已知局限：Pending 任务占住额度；截止时间同时计入 Pending 和运行；“超过单节点容量”归为总量不足；没有合格节点时接受的超限任务会一直排队；容器中不支持 K 模式；SQLite 读延迟未验证；RUNNING 期间 Job 被外部删除后任务卡住
- [x] `make check`、`make smoke`、`make e2e` 通过，默认 CI 不依赖集群
- [x] 审查发现按 `agent-prompts.md` 第 6 节追加到本票 Comments，逐条写明实现者和发现者（A、B、C）

## Comments

- 来自 02：预览开关是 `cmd/platform/main.go` 中的 `previewEnv`，在 `observeCluster` 里检查。删除它时，一并删除测试中的 `t.Setenv(previewEnv, …)`，并把 `docs/guide.md` 和 README 中“`--mode=k8s` 尚未就绪，平台会拒绝启动”的说法改掉。kind 自测中，可分配量变化要等 kubelet 更新 allocatable（约 6 秒），节点暂停约 53 秒后才变为 NotReady，写证据脚本的等待条件时要考虑这两个时长。
- 来自 04：正式证据请从 `execution.jobName`、`jobUid`、`podPhase`、`podNode`、`observedAt` 核对执行信息。JOB_CREATED 带 `details.jobUid`，POD_STARTED 带 `details.nodeName`，按 task 容器的 `startedAt` 核对时间。事件按写入顺序排列。04 的两次预览自测仅作开发验证，正式证据仍须独立采集，更新设计说明时同步摘要、分工图和第 4 问的开发进展。
- 来自 05：正式证据请独立采集。核对 `execution.failureReason` 与 FAILED 事件的 `details.reason` 均等于 Job 的 Failed 条件的 reason，按 `details.released.round` 和 `details.released.gpus` 核对归还。结束事件之后可能补入 POD_STARTED，须按事件类型计数。截止时间从 Job 的 `status.startTime` 起算，区别 FailureTarget 和 Failed，并核对 A 的 `endedAt` 与 B 的 `admittedAt`。成功 Job 从完成时刻核对 300 秒 TTL。05 的预览自测不作为正式证据。
- 来自 06：正式验收例 7 请独立采集。按任务 ID 和托管者跟踪 Job 与 Pod，分别记录消失时刻，同时轮询详情和 `/api/cluster`。用 202 的 `changed=true`、`endedAt=null` 和唯一的 `CANCEL_REQUESTED` 核对受理，取消中仍占额度，重试为 202 且 `changed=false`。按事件类型核对唯一的 `CANCELED` 及 `details.released.round`、`gpus`，清理后重试为 200 且 `changed=false`。06 自测中对象消失和已取消落在同一轮采样，无法据此证明先后。正式证据应保留各自观测时间，分辨不出顺序时如实说明。保留 README 中未记 UID 的同名 Job 已在删除中时可能持续占用额度的限制。

### 验收与证据

- 2026-12-20。[平台实测与复跑命令](../../../docs/evidence/k8s-dispatch.md)关联 REQ-021。使用专用 kind 集群和临时数据库，未启用预览开关。原始记录在 `.local/reports/k8s-dispatch/`。001 调试额度，002 独立采集验收例 2、4–7，003 验证有平台对象时阻止启动，004、005 验证中断和平台失联后的清理。最后删除本轮集群及临时配置，原有 `kind` 集群和默认上下文保留。
- 002 的 `running.png` 与 `pending.png` 用 Chromium 打开本机网址截图后目视核对。成功任务解除保护后保留至完成后 300.026 秒。A 在 121.023 秒后失败，B 同时放行。取消期间确认仍占用 2 GPU，Pod 和 Job 分别在 6.369、6.377 秒后消失，6.472 秒首次从 HTTP 观察到已取消。每条路径均只有一条结束事件，轮次和额度正确。
- 门禁条件 3–5 在本票平台实现上实测，原始记录为 `.local/reports/k8s-gate/` 的 071、072、073，三次均通过离线核对。两个依赖方向测试、验收例 18 的事务故障注入通过。实现后和审查修复后分别运行 `make check`、`make smoke`、`make e2e`，均通过。默认 CI 无集群依赖。
- 复核时用临时副本分别破坏额度、身份、事件唯一性、等待阶段、截止时间、失败原因、前台级联删除、受理和重试、终态时间、TTL 与残留列表等记录，确认核对脚本拒绝异常记录，原始 002 仍通过。修复只涉及脚本和证据说明，未重新采集完整四条路径。

### 内部审查与复核

本轮由 A 实现，A 内部按规范和规格分别审查。B、C 未参与。两项审查都指出的清理问题合并记录。

- 实现者 A，发现者 A（规范、规格）。原清理逻辑逐个读取任务详情，HTTP 失联会跳过外部阻塞 Job 和后续对象。改为停止临时平台后按本轮任务 ID、名称、轮次和托管者或阻塞标签清理，按 UID 删除，移除保护时核验 UID、标签和目标 finalizer，分别尝试并汇总错误。005 在 A 已 Pending 时停止临时平台，HTTP 请求失败，实验如实退出 1，独立列举无残留，门禁条件 1 通过。
- 实现者 A，发现者 A（规范）。把 002 的 Job 删除通知接收时间推迟 10 毫秒，原核对错误地要求它早于平台记录的结束时间。现在按 Pod 容器终止与 Job 条件的时间比较成功路径，取消路径区分平台记录与首次 HTTP 终态观察。延迟通知仍早于 HTTP 观察时提示时间差，发现终态早于最后一次取消中请求或 HTTP 终态早于删除通知则不能通过。
- 实现者 A，发现者 A（规范，判断项）。Pod 的控制器 UID 核验与已有辅助函数重复，现复用 `controlledBy`，同时复用 `blockerStartedAt` 核对占用容器。两项实验共用原始 watch 流读取。空列表和版本检查仍就近保留，便于分别保存 06 的分阶段快照与本票的 Job、Pod 快照。
- 实现者 A，发现者 A（规格）。将成功任务的结束时间和事件一起推迟到解除保护通知之后，原核对仍通过。现在核对首次不带保护的通知与 `endedAt`，并比对快照和监听中的同一对象版本。修改后的反例被拒绝，真实 002 通过。严格提交顺序仍由故障注入证明。

### 后续范围

本组工单到 07 结束，仓库内尚无 09K 或阶段 10 的目标票。按规格，客户端超时后的迟到创建、外部删除、崩溃恢复、取消与完成竞争及重启后的写侧对账留给 09K。平台同名认领只有客户端测试。阶段 10 需在 `docs/verification.md` 中关联 REQ-021 的单元、客户端、HTTP 测试和本次平台证据，并保留仍适用的已知局限。
