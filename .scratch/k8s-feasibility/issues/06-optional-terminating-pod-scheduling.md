# 06: 补充实验：终止期调度失败（可选）

**What to build:** 时间预算允许时，开发者能看到资源在 Pod 终止期间仍被占用：旧 Job 被删除后、旧 Pod 尚未消失时，新提交的同规格 Job 因 GPU 不足调度失败，直到旧 Pod 消失后才被调度。结果作为条件 5 的额外证据，不替代 05 的重新列举与最小对账。

**Blocked by:** 02: 验证扩展资源参与调度（条件 2）；03: 门禁程序骨架与资源监听（条件 4）

**Status:** resolved

规格：`.scratch/k8s-feasibility/spec.md`（可选补充：终止期调度失败、Further Notes 中 Job 替换 Pod 的时机）

- [x] 开始前确认剩余时间预算；预算不足时不执行，在证据文件中注明“未执行（时间预算）”后关闭本票
- [x] 4-GPU 的 Job 设置 60 秒终止宽限期，Pod 收到终止信号后继续运行到宽限期结束
- [x] 删除整个 Job（不只删 Pod），或在 Job 上显式设置 `podReplacementPolicy: Failed`，避免替换 Pod 参与竞争
- [x] 旧 Pod 出现删除时间戳后，立即提交同样申请 4 个 GPU 的新 Job
- [x] 用门禁程序的 watch 日志和 Event 对象核对时间顺序：旧 Pod 删除时间戳 → 新 Pod 出现 `Insufficient nvidia.com/gpu` 调度失败（PodScheduled=False）且旧 Pod 仍存在 → 旧 Pod 删除通知 → 新 Pod 被调度。**实测最后两步顺序相反。**
- [x] 反例检查：核对新 Pod 是否在旧 Pod 消失前被调度、失败原因是否为 GPU 不足、是否在旧 Pod 出现删除时间戳后观察到失败。**三轮均出现提前绑定反例。**
- [x] 在证据文件条件 5 小节中以“补充证据”记录结果、时间戳和事件顺序

## Comments

- 已完成实验与核对，**补充实验未通过**。065–067 均观察到旧 Pod 终止期间新 Pod 因 GPU 不足调度失败。旧 Pod 进入 Failed 后，新 Pod 在旧 Pod 删除通知之前已绑定。首次绑定版本的快照中两个 Pod 同时存在。
- 见[条件 5 补充证据和复跑步骤](../../../docs/evidence/k8s-gate.md#补充证据--终止期调度失败)。条件 5 仍以[工单 05](05-relist-and-minimal-reconcile.md)的重新列举与最小对账为准。
