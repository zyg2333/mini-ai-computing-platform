# 04: Kubernetes 设计说明摘要与分工图

**What to build:** 面试官打开 Kubernetes 设计说明，第一屏就是摘要：五个问题各两三句话的简答，一张平台与 kube-scheduler 的分工图，以及指向独立 Job 示例 S1 的链接，符合原题“简要文字或架构图与 YAML 示例”。正文保持不变，作为详细说明和证据。

**Blocked by:** 01（README 按原题清单重构）

**Status:** resolved

规格：`.scratch/baseline-release/spec.md`（Kubernetes 设计说明的摘要、对外文档的用语；验收例 10；用户故事 24–26）

- [x] 在设计说明开头、现有第 0 节之前新增「摘要」一节，正文其余部分不改
- [x] 五问各用两三句话回答，结论与正文一致；明确说明集群执行尚未接入平台，不声称已通过
- [x] 一张 Mermaid 分工图：平台负责队列、按额度放行、生成 Job 和回写结果；kube-scheduler 负责选择节点和绑定；真实 GPU 环境中由 kubelet 和 device plugin 分配设备。图中注明本期 kind 实验只登记 GPU 数量、没有 device plugin，只验证按数量调度；平台到集群的派发和回写标为“进行中”
- [x] 用链接指向正文中的 S1，不在摘要中再嵌一份 YAML
- [x] 摘要不出现阶段编号、阶段名和运行编号，运行编号只留在正文证据行
- [x] README 的 Kubernetes 设计一节写一两句话加链接，完成度表“Kubernetes 设计说明”一行指向摘要
- [x] 人工逐问对照摘要与正文的结论，确认没有矛盾，结果追加到本票 Comments
- [x] `make check` 通过，现有的设计文档与金标准一致性测试不变且通过

## Comments

- 来自 01：`README.md` 完成度表的 `Kubernetes 设计说明` 行当前状态为 `部分完成`（注明“正文与 YAML 已完成，开篇摘要与分工图未开始”），`## Kubernetes 设计` 节末尾也注明开篇摘要与分工图尚未补充，`## 已知限制与未完成项` 第 3 条包含该项。交付摘要与分工图后，除了将完成度表入口指向摘要，同步把该行状态改为 `已完成`，更新 `## Kubernetes 设计` 节措辞并在已知限制中移除对应未交付项。
- 人工逐问对照 `docs/k8s-design.md` 的 `## 摘要` 与正文第 1–5 节，确认无矛盾：
  - 第 1 问（字段映射）：摘要与第 1 节核对一致，均说明 `jobmanifest.NewJob` 为纯函数、确定性名称与归属标签、`nvidia.com/gpu` 请求与上限相等、任务名仅作 Job 注解展示不参与身份判定、固定清理与重启字段、运行秒数参数 `N`（默认 60 秒）与 `activeDeadlineSeconds = N + 60`、托管与独立形态两处差异，以及五项不映射字段（提交序号、提交时间、状态、排队原因、放置节点），通过 `[独立示例](#独立示例)` 指向 S1 且未重复嵌入 YAML。
  - 第 2 问（GPU 声明与分配）：摘要与第 2 节核对一致，明确 `requests`/`limits` 相等声明整数 `nvidia.com/gpu`、`nodeSelector` 限定候选节点、`kube-scheduler` 按标签/污点/单节点剩余 `allocatable` 过滤再经打分插件选节点并绑定（不保证 Best Fit，默认打分是否考虑 GPU 未核实）、真实 GPU 环境由 `kubelet` 和 device plugin 分配设备，且本期 kind 实验仅通过 Node `status` 子资源登记模拟 GPU 数量、不含 device plugin，只验证按数量调度。
  - 第 3 问（Pending 排查）：摘要与第 3 节核对一致，按 `spec.nodeName` 与 `PodScheduled` 区分“尚未调度”（排查 `FailedScheduling`、节点标签/污点/已分配 GPU，含集群侧资源碎片与宽限期内占用）与“已绑定节点仍 Pending”（排查容器 `state.waiting.reason`），并说明计入 Pending 的 `activeDeadlineSeconds` 到期后以 `DeadlineExceeded` 失败，平台记失败并归还额度仍属设计、尚未接入。
  - 第 4 问（运行状态获取）：摘要与第 4 节核对一致，明确平台侧监听、状态回写、额度归还与写侧对账尚未接入（仅独立原型在 kind 上验证过监听、只读对账和 GPU 释放时机）；设计上使用 informer 按托管者标签和 GPU 节点标签监听并核对身份，重启对账遇失败或空列表一律记为 Unknown 不归还额度，区分放行/Pending/实际运行/终态，确认 `Complete=True` 或 `Failed=True` 后先持久化并最多归还一次额度，再移除 `result-sync` finalizer 放行 TTL 清理。
  - 第 5 问（职责分工）：摘要与第 5 节及架构 §6 核对一致，对照模拟模式与 Kubernetes 模式的队列/放行（申请 GPU 数不超过最大单节点容量，且已放行额度加本次申请不超过合格节点的可分配总量）/选节点/设备分配分工，说明不跟踪单节点空闲量可能引发集群侧资源碎片 Pending，当前设计靠截止时间到期失败兜底并核实终态后归还额度（派发、回写与兜底均在开发中）。
- Mermaid 分工图覆盖平台（队列与按额度放行、生成托管 Job、回写结果并归还额度）、`kube-scheduler`（选择节点并绑定）、`kubelet` 与 device plugin（真实 GPU 环境中分配设备），注明 kind 实验只登记 GPU 数量、没有 device plugin、只验证按数量调度，并将派发和状态监听/回写标为“进行中”。
- 核对对外用语与链接：`docs/k8s-design.md` 仅在现有第 0 节前插入 `## 摘要`，正文其余部分及 `internal/jobmanifest/designdoc_test.go` 未改动；`## 摘要` 与 `README.md` 变更中无阶段编号、阶段名、运行编号或“门禁”字样；摘要内 6 处锚点及 `README.md` 指向 `#摘要`、`#独立示例` 的链接均有效。`README.md` 已按来自 01 的要求同步更新完成度表、`## Kubernetes 设计` 及已知限制条目。
- 内部双轴审查（Standards + Spec）后修正了 5 处措辞：统一术语“删除保护”“最大单节点容量”，在 Q1 补齐不映射字段“提交时间”并将 `N` 明确为“运行秒数参数 `N`”，在 Q2 拆开过滤与打分表述并注明默认打分是否考虑 GPU 尚未核实。修正后复跑 `go test -v ./internal/jobmanifest`（含 `TestDesignDocEmbedsStandaloneGolden`）与完整 `make check` 均通过。
- 外部独立审查后进一步修正两项：在第 5 问补齐放行判断的“已放行额度”累计约束，与正文第 5 节及架构 §6 一致；同时将导语与五问精简至约 1,621 个可见字符（将固定字段清单、等待原因枚举等细节留在正文），改善首屏可读性并再次逐问复核无矛盾。复跑 `go test -v ./internal/jobmanifest` 与完整 `make check` 均通过。本工单无留给后续工单的新增要求。
