# 04: Kubernetes 设计说明摘要与分工图

**What to build:** 面试官打开 Kubernetes 设计说明，第一屏就是摘要：五个问题各两三句话的简答，一张平台与 kube-scheduler 的分工图，以及指向独立 Job 示例 S1 的链接，符合原题“简要文字或架构图与 YAML 示例”。正文保持不变，作为详细说明和证据。

**Blocked by:** 01（README 按原题清单重构）

**Status:** ready-for-agent

规格：`.scratch/baseline-release/spec.md`（Kubernetes 设计说明的摘要、对外文档的用语；验收例 10；用户故事 24–26）

- [ ] 在设计说明开头、现有第 0 节之前新增「摘要」一节，正文其余部分不改
- [ ] 五问各用两三句话回答，结论与正文一致；明确说明集群执行尚未接入平台，不声称已通过
- [ ] 一张 Mermaid 分工图：平台负责队列、按额度放行、生成 Job 和回写结果；kube-scheduler 负责选择节点和绑定；真实 GPU 环境中由 kubelet 和 device plugin 分配设备。图中注明本期 kind 实验只登记 GPU 数量、没有 device plugin，只验证按数量调度；平台到集群的派发和回写标为“进行中”
- [ ] 用链接指向正文中的 S1，不在摘要中再嵌一份 YAML
- [ ] 摘要不出现阶段编号、阶段名和运行编号，运行编号只留在正文证据行
- [ ] README 的 Kubernetes 设计一节写一两句话加链接，完成度表“Kubernetes 设计说明”一行指向摘要
- [ ] 人工逐问对照摘要与正文的结论，确认没有矛盾，结果追加到本票 Comments
- [ ] `make check` 通过，现有的设计文档与金标准一致性测试不变且通过
