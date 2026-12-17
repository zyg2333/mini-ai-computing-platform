# 02: 验证扩展资源参与调度（条件 2）

**What to build:** 开发者在实验集群上运行一组固定的 Job 实验，能看到集群调度器按 `nvidia.com/gpu` 请求筛选节点：放得下的被放到对应节点，放不下的 Pending 且原因是 GPU 不足，资源释放后重新放置，碎片场景下单节点不足的请求保持 Pending，不申请 GPU 的对照 Job 不受影响。条件 2 的证据写入证据文件。

**Blocked by:** 01: 建立实验集群并登记模拟 GPU（条件 1）

**Status:** resolved

规格：`.scratch/k8s-feasibility/spec.md`（集群脚本、各项条件的判定标准第 2 行、判定口径、证据存放）

- [x] 实验清单使用 spec 中记录的 busybox digest，设置 `imagePullPolicy: Never`，Job 通过 nodeSelector 选择平台标签，除此之外不加放置约束
- [x] 实验脚本执行前检查 context，所有等待都是“轮询直到满足或超时”
- [x] 依次提交申请 4、2、1 个 GPU 的 Job：前两个分别落到 4-GPU 和 2-GPU 节点；第三个 Pending，调度失败的 Event 对象含 `Insufficient nvidia.com/gpu`
- [x] 删除 4-GPU 的 Job 后，Pending 的 Job 被调度
- [x] 构造“全局空闲 5 个、单节点最多空闲 3 个”的碎片场景，申请 4 个 GPU 的 Job 保持 Pending，原因为 GPU 不足
- [x] GPU 已占满时提交不申请 GPU 的对照 Job，它被调度
- [x] 反例检查：任何节点上 GPU 请求合计都不超过登记数；Pending 原因不是污点、镜像或 CPU；控制面上没有 GPU Pod
- [x] 证据保存：清单、Pod 列表（含所在节点）、Event 对象、节点已分配资源；原始输出在本地报告目录
- [x] 在证据文件中填写条件 2 的结果、实际命令、关键输出摘录和反例检查情况，并注明集群不保证 Best Fit
- [x] 实验结束后清理本条创建的 Job，不影响后续条件

## Comments

- 实现前 HEAD 为 `9aa07e052a4123326eae704f3a1f3b58cdee65ed`。实现提交为 `428c89e3c9f7f0819f453789e21cede7e0ca0dff`。内部评审修复及 026、027 实测的代码 HEAD 为 `a3077c13500c95aed9c0934c94d8f80dfb9b7c96`。
- 条件 2 **实现者实测通过，待开发者判定**。[工单 08](08-evidence-summary-and-handoff.md) 跟踪开发者判定。见[证据与复跑步骤](../../../docs/evidence/k8s-gate.md#条件-2--扩展资源参与调度)。026 和 027 均验证了满载、无 GPU 对照、释放后原 Pod 获调度和资源碎片。没有超额分配或控制面 GPU Pod。调度结果不保证 Best Fit。
- 内部评审后改为按本轮唯一标签清理，轮询等待工作节点的临时污点消退，并校验观测参数。中断、同前缀 Job 隔离和临时污点的回归检查通过。Bash 语法、Node.js 脚本类型检查、`make check` 和 `make smoke` 均通过。
- 本地报告位于 `.local/reports/k8s-gate/`。013 存放检查日志与提交记录，014 为专用集群重建，015–027 为分步实验、异常检查和复测。已确认无残留 Job 或 Pod，随后清理了本次新建的实验集群。未改动原有集群和默认 context。
- 独立评审后，`c55827d` 修复进程组中断导致清理管道断开，`78db30c` 按相邻阶段核对 Pod UID，并要求碎片复查有新增调度失败记录。033 的 SIGINT 回归、034 和 035 的完整实测与快照回放均通过。029 集群保留供后续实验使用，命名空间内无 Job 或 Pod。
- 原 013 目录未单独保存检查器的类型检查日志。本次用 TypeScript 5.9.3 的 `--allowJs --checkJs --noEmit` 分别复查 `a3077c1` 和 `78db30c`，退出码均为 0，命令、脚本哈希与结果见 `028/typecheck-a3077c1.log` 和 `028/typecheck.log`。
