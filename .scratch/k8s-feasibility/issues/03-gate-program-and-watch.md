# 03: 门禁程序骨架与资源监听（条件 4）

**What to build:** 开发者运行门禁程序的监听子命令，就能看到实验集群中平台节点、平台 Job 和 Pod 的每一次变化，按时间顺序逐行输出。改变节点的模拟 GPU 登记、运行并删除一个短 Job 时，日志中按序出现对应的 watch 通知，并与同时段 kubectl 快照一致。条件 4 的证据写入证据文件。门禁程序同时确立后续子命令共用的 context 检查、Job 命名规则和归属标签。

**Blocked by:** 01: 建立实验集群并登记模拟 GPU（条件 1）

**Status:** ready-for-agent

规格：`.scratch/k8s-feasibility/spec.md`（范围与产物、门禁程序“监听”、术语、各项条件的判定标准第 4 行、测试接缝）

- [ ] 门禁程序是独立的命令入口，使用 client-go；与平台进程无关，不读写平台数据库；`make check` 仍然不需要集群
- [ ] 门禁程序启动时检查 context 是否为 `kind-mini-ai-gate`，不符即非零退出
- [ ] 提供共用的 Job 命名规则 `mini-ai-t<任务ID>-r<轮次>`，超过 63 个字符时报错，并有单元测试
- [ ] 提供共用的三个归属标签（托管者、任务 ID、轮次）及“三个标签全部吻合才属于平台”的判定，并有单元测试
- [ ] 监听子命令用 informer 监听带平台标签的 Node、带托管者标签的 Job 和 Pod
- [ ] 每条 watch 通知输出一行：时间、对象类型、通知类型、名称、resourceVersion，以及节点 GPU capacity 与 allocatable、Job 的运行数、成功数、失败数、Pod 的阶段和所在节点
- [ ] 日志只基于 watch 通知，不把 Event 对象当作状态来源
- [ ] 实测：把 2-GPU 节点的登记改为 3 再改回 2，日志中按序出现节点修改通知且 allocatable 变化正确
- [ ] 实测：运行一个带托管者标签的短 Job 直到完成再删除，日志中按序出现 Job 从运行到成功、Pod 从 Pending 到 Running 到 Succeeded 再到删除的通知
- [ ] 同时段保存 kubectl 快照，核对与 watch 日志一致
- [ ] 在证据文件中填写条件 4 的结果、实际命令、关键日志摘录和反例检查情况；若只有 `kubectl -w` 的输出，记为未确认
