# 01: 建立实验集群并登记模拟 GPU（条件 1）

**What to build:** 开发者从集群不存在开始，用脚本建出专用 kind 实验集群：一个控制面节点和两个带平台标签的工作节点，分别登记 4 个和 2 个模拟 GPU，并用只读校验确认 kubelet 已接受登记。整个过程可以从零重复，也能清理干净；脚本绝不会操作本机其他集群。条件 1 的证据写入仓库内的证据文件。

**Blocked by:** None (can start immediately)

**Status:** ready-for-agent

规格：`.scratch/k8s-feasibility/spec.md`（集群与隔离、集群脚本、各项条件的判定标准第 1 行、判定口径、执行顺序与时间预算、证据存放、Further Notes）

- [ ] 集群名固定为 `mini-ai-gate`，命名空间为 `mini-ai-gate`；每个脚本执行前检查当前 context 是否为 `kind-mini-ai-gate`，不符即非零退出且不做任何操作
- [ ] 集群声明包含一个控制面节点和两个工作节点；工作节点在声明中带 `mini-ai-platform.io/gpu-node=true`，可选附加 `node-a`、`node-b` 别名标签
- [ ] 建群脚本从集群不存在开始建群，把本机 `busybox:latest`（spec 中记录的 digest）装入集群，并进入节点确认镜像存在；若 `kind load` 失败，改用按平台导出再导入，并在证据中记录
- [ ] 登记脚本对 Node 的 status 子资源打补丁，使 `-worker` 登记 4 个、`-worker2` 登记 2 个 `nvidia.com/gpu`，并轮询等待 allocatable 同步；重复执行结果不变
- [ ] 校验脚本只读，断言：3 个节点 Ready；恰好两个工作节点带平台标签；两个工作节点的 capacity 与 allocatable 分别为 4 和 2；控制面无 GPU 且带 NoSchedule 污点。不满足时输出当前状态并非零退出
- [ ] 清理脚本只删除实验集群
- [ ] 所有等待都是“轮询直到满足或超时”，不用固定等待
- [ ] 记录第一次建群的时间作为 4 小时预算的起点
- [ ] 实测：完整执行两轮“删除 → 建群 → 登记 → 校验”，第二轮后再执行一次登记，然后重启两个工作节点容器再校验，记录登记是保持、被检测出并恢复，还是被静默清零
- [ ] 原始输出按运行编号保存在 `.local/reports/k8s-gate/` 下
- [ ] 建立证据文件 `docs/evidence/k8s-gate.md` 的骨架（环境、工具版本、模拟资源方式、各条件小节、未验证项），并填写条件 1：结果（通过、未通过或未确认）、实际命令、关键输出摘录、反例检查情况；去掉家目录路径和 kubeconfig 内容
- [ ] 若条件 1 未通过，在证据中写明，并按 spec 停止后续条件的实测（其余条件记为未确认）
