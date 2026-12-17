# 03: 门禁程序骨架与资源监听（条件 4）

**What to build:** 开发者运行门禁程序的监听子命令，就能看到实验集群中平台节点、平台 Job 和 Pod 的每一次变化，按时间顺序逐行输出。改变节点的模拟 GPU 登记、运行并删除一个短 Job 时，日志中按序出现对应的 watch 通知，并与同时段 kubectl 快照一致。条件 4 的证据写入证据文件。门禁程序同时确立后续子命令共用的 context 检查、Job 命名规则和归属标签。

**Blocked by:** 01: 建立实验集群并登记模拟 GPU（条件 1）

**Status:** resolved

规格：`.scratch/k8s-feasibility/spec.md`（范围与产物、门禁程序“监听”、术语、各项条件的判定标准第 4 行、测试接缝）

- [x] 门禁程序是独立的命令入口，使用 client-go；与平台进程无关，不读写平台数据库；`make check` 仍然不需要集群
- [x] 门禁程序启动时检查 context 是否为 `kind-mini-ai-gate`，不符即非零退出
- [x] 提供共用的 Job 命名规则 `mini-ai-t<任务ID>-r<轮次>`，超过 63 个字符时报错，并有单元测试
- [x] 提供共用的三个归属标签（托管者、任务 ID、轮次）及“三个标签全部吻合才属于平台”的判定，并有单元测试
- [x] 监听子命令用 informer 监听带平台标签的 Node、带托管者标签的 Job 和 Pod
- [x] 每条 watch 通知输出一行：时间、对象类型、通知类型、名称、resourceVersion，以及节点 GPU capacity 与 allocatable、Job 的运行数、成功数、失败数、Pod 的阶段和所在节点
- [x] 日志只基于 watch 通知，不把 Event 对象当作状态来源
- [x] 实测：把 2-GPU 节点的登记改为 3 再改回 2，日志中按序出现节点修改通知且 allocatable 变化正确
- [x] 实测：运行一个带托管者标签的短 Job 直到完成再删除，日志中按序出现 Job 从运行到成功、Pod 从 Pending 到 Running 到 Succeeded 再到删除的通知
- [x] 同时段保存 kubectl 快照，核对与 watch 日志一致
- [x] 在证据文件中填写条件 4 的结果、实际命令、关键日志摘录和反例检查情况；若只有 `kubectl -w` 的输出，记为未确认

## Comments

- 实现前 HEAD 为 `33e6dc1666dde145da248a36adb9498db95a7063`。实现提交为 `6d8611eecc6a42b379790c77c023953802344cd0`。内部评审修复和复测后的代码 HEAD 为 `2208468365ddb7baeb66a0ed4bfc3d9a012eeb03`。
- 条件 4 **实现者实测通过，待开发者判定**。见[证据和复跑步骤](../../../docs/evidence/k8s-gate.md#条件-4--观察变化)。037 和 042 的 client-go informer 各记录 22 条通知，节点 GPU 登记 2 → 3 → 2、Job 运行到成功、Pod 各阶段和删除均与同时段快照相符。
- 评审后将短 Job 模板移入 deploy，清理按三个归属标签匹配，核对新增、修改、删除顺序及 Job 初始计数。036–042 的本地记录在 `.local/reports/k8s-gate/`，涵盖 context 拒绝、托管者过滤、中断清理、跨轮次隔离和回放反例。042 确认节点恢复，实验命名空间没有 Job 或 Pod。保留 029 集群供后续工单使用。
- 命名和归属单元测试、Go 竞态检查、Bash 语法和核对脚本类型检查通过。设置 `KUBECONFIG=/dev/null` 执行 `make check`、`make smoke` 均通过。
- 独立评审后，`eddccd5` 修复监听退出错误丢失，补充断流和实测模板归属测试。`77d0293` 补齐通知序列检查、精确版本快照和可复跑的反例检查。044 复现 Pending 快照竞态，045–048 复测通过，049–050 调度与中断回归通过。详见[复测记录](../../../docs/evidence/k8s-gate.md#独立评审后的复测)。
- 本票关闭表示实现与实测已完成。[工单 07](07-developer-rerun-cluster-setup.md)跟踪条件 1 的开发者独立复跑与判定，[工单 08](08-evidence-summary-and-handoff.md)跟踪条件 4 的开发者判定。
