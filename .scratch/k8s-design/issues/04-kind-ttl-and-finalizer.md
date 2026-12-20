# 04: kind 实验 2：TTL 与删除保护

**What to build:** 开发者能用同一脚本核实托管 Job 的清理行为：Job 正常结束、TTL 到期后，删除保护挡住删除，对象仍然存在；移除删除保护后，Job 和 Pod 很快消失。实验中断时，脚本先核对 UID 和归属，再解除本轮对象的保护，不留下卡在 Terminating 的 Job。结果进入证据文档，设计文档中对应的“未验证”换成实测编号。

**Blocked by:** 03（kind 实验 1、3：截止时间计入 Pending 与终止宽限）

**Status:** resolved

规格：`.scratch/k8s-design/spec.md`（待实测项 2 及实验隔离要求；截止时间和清理）。时间不足时，规格允许本票推迟到 08K。推迟时，设计文档保持“未验证”，在已知限制中写明原因和“转交 08K”，并在访谈手册 08K 小节中注明。

- [x] 在 03 的脚本中加入 S2 的实验，沿用其初始断言、本轮标签、UID 与归属核对、结束断言和中断处理
- [x] 创建 S2 并等它正常结束，记录 Job 完成时刻、TTL 到期后出现删除时间戳的时刻，以及 finalizer 列表和 Pod 的变化
- [x] 用 `kubectl patch` 移除 `mini-ai-platform.io/result-sync` 之前，先核对 UID 和归属；记录移除后 Job 和 Pod 消失的时刻
- [x] 判据（TTL 控制器用前台级联删除，`foregroundDeletion` 本身也会让 Job 暂时留存，需要排除）：
  - TTL 到期后 Job 带删除时间戳；
  - 关联 Pod 全部消失、Job 的 finalizer 只剩 `result-sync` 后，Job 仍然存在，保持 30 秒；
  - 只移除 `result-sync` 后，Job 在 60 秒内消失。

  不符合时，改写设计文档中托管 Job 的清理说法，并在访谈手册 08K 小节追加事项
- [x] 正常退出和中断时，清理都先按 UID 和归属核对，再移除 `result-sync`（patch 的请求体携带 UID 作为前置条件），然后删除；清理后断言没有本轮 Job 或 Pod
- [x] 精选证据追加到 03 建立的证据文档；原始输出留在本地
- [x] 把设计文档中对应的证据行更新为“06 kind 实测（运行编号）”
- [x] 更新证据后重新执行验收例 8，结果追加到本票 Comments
- [x] 结束前检查本次新增的文件，包括被 Git 忽略的文件，清理临时产物

## Comments

- 来自 01：实验 2 直接使用 `internal/jobmanifest/testdata/S2.yaml`，只在提交副本上注入本轮标签。S2 申请 2 个 GPU，与 S1 同名。核对本轮标签、UID、托管者 `mini-ai-platform`、任务 ID 和轮次后，只移除本轮对象的 `mini-ai-platform.io/result-sync`。
- 来自 02：实验完成后把 `docs/k8s-design.md` 第 1 问、第 4 问证据行中“待 04”的部分和已知限制 10 改为“06 kind 实测（运行编号）”，同步 README“已知限制与后续工作”中的设计说明一条。推迟到 08K 时，在已知限制 10 写明原因和“转交 08K”，并与第 0 节对推迟的说明保持一致。不成立时改写第 1 问“两种形态”表的清理一行和第 4 问的“资源释放与结果回写”。
- 来自 03：在 `scripts/kind/test-design.sh` 与 `scripts/kind/design.mjs` 的同一入口接入 S2，在 `run.log` 中记录 S2 文件的校验和。复用逐项初始检查、随机标签、UID 恢复、独立进程组和退出清理。S2 与 S1 同名，创建前须确认前一项已清空。正常退出及中断清理都须核对本轮标签、名称、任务 ID、轮次、托管者与 UID，再用含 UID 前置条件的 patch 只移除 `result-sync`。沿用新运行编号，将实测追加到 `docs/evidence/k8s-design.md`，原始输出留在 `.local/reports/k8s-design/`。更新第 0 节、证据行、已知限制 10 和 README 时保留 011 的独立 Job 结论，并重做验收例 8。
- 来自 03：独立 S1 的实测编号现为 011、013、017，更新证据行时保留这三轮。脚本目录中 `design-pod.mjs` 共用 Pod 归属和运行判据，`design-deadline.mjs` 处理观察时限。一次 `cleanup` 只接收同一轮标签的对象，不同标签分开清理。修改入口后保留 `run.log` 中的脚本校验和，`make test` 已覆盖 `design-deadline.test.mjs` 和 `check-design.test.mjs`，集群实验仍手动运行。
- 2026-12-20 完成。用 `scripts/kind/test-design.sh 新编号` 顺序执行实验 1、3、2，环境、完整命令和离线核对见 [06 kind 实测](../../../docs/evidence/k8s-design.md)。019、022 中，S2 正常完成 300 秒后出现删除时间戳。Pod 先消失，排除 `foregroundDeletion` 后只剩 `result-sync`，Job 分别保留 30.003、30.001 秒。从发起 patch 到收到同一 Job 的 DELETED 分别用时 115、437 毫秒，判据通过。
- 018、020 用 `--interrupt-ttl` 在 S2 创建成功、记录 UID 前触发中断。按本轮标签和名称找回 UID，核对归属后，只移除 `result-sync` 再删除。JSON Patch 携带 UID、标签和目标 finalizer 的前置条件。对照 Job 的 UID 未变，清理后均无残留，节点校验通过。
- 内部审查后，TTL 回放按 UID 分别核对所有关联 Pod，以最后一个消失的时刻为准。统一事件时序检查，计时边界与文件名解耦。021 的定时器到期时 UTC 证据只有 29.230 秒，核对器拒绝该轮，清理通过。修复后确认 UTC 间隔也满 30 秒才进入正常移除步骤，022 复测通过。多 Pod、时钟回拨与停滞的反例由离线测试覆盖。
- 更新证据后重做验收例 8，通过。五问末尾均有证据行，门禁及 06 的运行编号均可查。三项实验已完成，未将模拟 GPU 或脚本移除保护当作平台集成证据，未验证项注明原因与后续安排。第 1 问与已知限制均说明 `sleep N` 是替身、真实部署需要独立的最长运行时间策略。已知限制解释了仅支持批处理 Job 的原因。
- `go test -count=1 ./internal/jobmanifest`、`make check`、019 和 022 的三项离线回放通过。已核对新增文件、忽略项和复现入口，原始证据保留在 `.local/reports/k8s-design/018` 至 `022`。本次专用集群和临时产物已清理。实验 2 无需转交 08K，本票未新增后续工单要求。
- 2026-12-20 独立审查后复测。现场按 UID 等待所有已观察到的 Pod 删除，超时后复查原 Job，清理时使用 patch 返回的删除状态。离线核对补查 S2 的任务 ID 和轮次。023 中断演练和 024 三项实测通过，留存 30.001 秒，发起 patch 至收到删除事件用时 126 毫秒。详见[复测证据](../../../docs/evidence/k8s-design.md)。更新证据后重做验收例 8 通过，五问证据行与编号、平台集成边界、运行时限及批处理限制均符合规格。`make check` 通过，已核对忽略项并清理专用集群。
