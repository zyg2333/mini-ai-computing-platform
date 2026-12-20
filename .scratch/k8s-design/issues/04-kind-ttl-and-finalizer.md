# 04: kind 实验 2：TTL 与删除保护

**What to build:** 开发者能用同一脚本核实托管 Job 的清理行为：Job 正常结束、TTL 到期后，删除保护挡住删除，对象仍然存在；移除删除保护后，Job 和 Pod 很快消失。实验中断时，脚本先核对 UID 和归属，再解除本轮对象的保护，不留下卡在 Terminating 的 Job。结果进入证据文档，设计文档中对应的“未验证”换成实测编号。

**Blocked by:** 03（kind 实验 1、3：截止时间计入 Pending 与终止宽限）

**Status:** ready-for-agent

规格：`.scratch/k8s-design/spec.md`（待实测项 2 及实验隔离要求；截止时间和清理）。时间不足时，规格允许本票推迟到 08K。推迟时，设计文档保持“未验证”，在已知限制中写明原因和“转交 08K”，并在访谈手册 08K 小节中注明。

- [ ] 在 03 的脚本中加入 S2 的实验，沿用其初始断言、本轮标签、UID 与归属核对、结束断言和中断处理
- [ ] 创建 S2 并等它正常结束，记录 Job 完成时刻、TTL 到期后出现删除时间戳的时刻，以及 finalizer 列表和 Pod 的变化
- [ ] 用 `kubectl patch` 移除 `mini-ai-platform.io/result-sync` 之前，先核对 UID 和归属；记录移除后 Job 和 Pod 消失的时刻
- [ ] 判据（TTL 控制器用前台级联删除，`foregroundDeletion` 本身也会让 Job 暂时留存，需要排除）：
  - TTL 到期后 Job 带删除时间戳；
  - 关联 Pod 全部消失、Job 的 finalizer 只剩 `result-sync` 后，Job 仍然存在，保持 30 秒；
  - 只移除 `result-sync` 后，Job 在 60 秒内消失。

  不符合时，改写设计文档中托管 Job 的清理说法，并在访谈手册 08K 小节追加事项
- [ ] 正常退出和中断时，清理都先按 UID 和归属核对，再移除 `result-sync`（patch 的请求体携带 UID 作为前置条件），然后删除；清理后断言没有本轮 Job 或 Pod
- [ ] 精选证据追加到 03 建立的证据文档；原始输出留在本地
- [ ] 把设计文档中对应的证据行更新为“06 kind 实测（运行编号）”
- [ ] 更新证据后重新执行验收例 8，结果追加到本票 Comments
- [ ] 结束前检查本次新增的文件，包括被 Git 忽略的文件，清理临时产物

## Comments

- 来自 01：实验 2 直接使用 `internal/jobmanifest/testdata/S2.yaml`，只在提交副本上注入本轮标签。S2 申请 2 个 GPU，与 S1 同名。核对本轮标签、UID、托管者 `mini-ai-platform`、任务 ID 和轮次后，只移除本轮对象的 `mini-ai-platform.io/result-sync`。
- 来自 02：实验完成后把 `docs/k8s-design.md` 第 1 问、第 4 问证据行中“待 04”的部分和已知限制 10 改为“06 kind 实测（运行编号）”，同步 README“已知限制与后续工作”中的设计说明一条。推迟到 08K 时，在已知限制 10 写明原因和“转交 08K”，并与第 0 节对推迟的说明保持一致。不成立时改写第 1 问“两种形态”表的清理一行和第 4 问的“资源释放与结果回写”。
- 来自 03：在 `scripts/kind/test-design.sh` 与 `scripts/kind/design.mjs` 的同一入口接入 S2，在 `run.log` 中记录 S2 文件的校验和。复用逐项初始检查、随机标签、UID 恢复、独立进程组和退出清理。S2 与 S1 同名，创建前须确认前一项已清空。正常退出及中断清理都须核对本轮标签、名称、任务 ID、轮次、托管者与 UID，再用含 UID 前置条件的 patch 只移除 `result-sync`。沿用新运行编号，将实测追加到 `docs/evidence/k8s-design.md`，原始输出留在 `.local/reports/k8s-design/`。更新第 0 节、证据行、已知限制 10 和 README 时保留 011 的独立 Job 结论，并重做验收例 8。
- 来自 03：独立 S1 的实测编号现为 011、013、017，更新证据行时保留这三轮。脚本目录中 `design-pod.mjs` 共用 Pod 归属和运行判据，`design-deadline.mjs` 处理观察时限。一次 `cleanup` 只接收同一轮标签的对象，不同标签分开清理。修改入口后保留 `run.log` 中的脚本校验和，`make test` 已覆盖 `design-deadline.test.mjs` 和 `check-design.test.mjs`，集群实验仍手动运行。
