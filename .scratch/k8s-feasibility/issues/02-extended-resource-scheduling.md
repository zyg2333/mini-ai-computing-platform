# 02: 验证扩展资源参与调度（条件 2）

**What to build:** 开发者在实验集群上运行一组固定的 Job 实验，能看到集群调度器按 `nvidia.com/gpu` 请求筛选节点：放得下的被放到对应节点，放不下的 Pending 且原因是 GPU 不足，资源释放后重新放置，碎片场景下单节点不足的请求保持 Pending，不申请 GPU 的对照 Job 不受影响。条件 2 的证据写入证据文件。

**Blocked by:** 01: 建立实验集群并登记模拟 GPU（条件 1）

**Status:** ready-for-agent

规格：`.scratch/k8s-feasibility/spec.md`（集群脚本、各项条件的判定标准第 2 行、判定口径、证据存放）

- [ ] 实验清单使用 spec 中记录的 busybox digest，设置 `imagePullPolicy: Never`，Job 通过 nodeSelector 选择平台标签，除此之外不加放置约束
- [ ] 实验脚本执行前检查 context，所有等待都是“轮询直到满足或超时”
- [ ] 依次提交申请 4、2、1 个 GPU 的 Job：前两个分别落到 4-GPU 和 2-GPU 节点；第三个 Pending，调度失败的 Event 对象含 `Insufficient nvidia.com/gpu`
- [ ] 删除 4-GPU 的 Job 后，Pending 的 Job 被调度
- [ ] 构造“全局空闲 5 个、单节点最多空闲 3 个”的碎片场景，申请 4 个 GPU 的 Job 保持 Pending，原因为 GPU 不足
- [ ] GPU 已占满时提交不申请 GPU 的对照 Job，它被调度
- [ ] 反例检查：任何节点上 GPU 请求合计都不超过登记数；Pending 原因不是污点、镜像或 CPU；控制面上没有 GPU Pod
- [ ] 证据保存：清单、Pod 列表（含所在节点）、Event 对象、节点已分配资源；原始输出在本地报告目录
- [ ] 在证据文件中填写条件 2 的结果、实际命令、关键输出摘录和反例检查情况，并注明集群不保证 Best Fit
- [ ] 实验结束后清理本条创建的 Job，不影响后续条件
