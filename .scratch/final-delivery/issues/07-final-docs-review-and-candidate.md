# 07: 文档终审并合入候选提交

**What to build:** 项目作者得到一次独立终审，确认以下三件事：README 和验证对照表中的每条完成声明都能定位到命令、实际结果和限制；契约与实现没有漂移；导读和文档对三条核心流程的描述与代码一致。成立的问题修复后，文档 PR 合入 `main`，得到候选提交 A。

**Blocked by:** 02、03、04、05、06

**Status:** resolved

规格：`.scratch/final-delivery/spec.md`（Implementation Decisions「审查」；用户故事 43–45）

- [x] 由未参与实现的工具审查，范围为规格「审查」的三项：
  1. 完成声明：README 与验证对照表逐行核对，包括新增的 REQ-021 测试位置和两条 kind 行。核对测试入口存在、测试内容与声明相符、命令能覆盖该测试、限制列准确
  2. 契约：请求与响应 ↔ 处理函数与前端调用
  3. 核心流程：调度、完成与取消的写入顺序、K 模式的派发与对账 ↔ 代码、导读和架构文档
- [x] 复核 README 中 REQ-021 保持“已完成，有已知限制”，已知限制与证据一致
- [x] 成立的问题按原实现者修复的流程处理，并写入对应工单的 Comments，逐条写明实现者和发现者（A、B、C）
- [x] 02–06 的文档改动作为一个 PR 合入 `main`，CI 为绿；记录合入提交的完整 SHA，作为候选提交 A
- [x] 本票自身的审查发现按 `agent-prompts.md` 第 6 节追加到本票 Comments

## Comments

- 来自 02：两张状态图只在本地用 mermaid 11 渲染过，请在 PR 页面确认 GitHub 能正常渲染，包括终态加粗和两条注释。三个饥饿数字按规格同时出现在“简化与不足”表和「其他限制」中，审查时请两处一起核对。
- 来自 03：A 参与了工单 03 的实现，03 的内部审查不能代替独立终审。请由未参与实现的工具逐行核对 REQ-021，区分平台同名认领（`dispatch_test.go`、`restart_test.go`）和可行性验证工具的认领（`claim_test.go`）。
- 来自 04：A 参与了 04 的实现，请由未参与实现的工具独立终审。确认文档 PR 的 CI 通过 Job YAML 一致性测试，并核对 README 指向需求 §6「范围外与交付方式」的链接。标签推送前，验证对照表中的版本链接仅核对目标地址。
- 来自 05：A 参与了 05 的实现。请由未参与实现的工具独立终审，05 的内部审查不替代终审。
- 来自 06：A 参与了 06 的实现，请由未参与实现的工具独立终审。核对截图时，顶栏的 `dev` 来自未注入 Git 版本的本地构建，详情图截于完成 A 之前。

### 独立终审

02 由 B 实现、A 独立审查。03–06 和 07 首轮修复由 A 实现，项目作者转交了 B（Claude Code）的只读独立终审。B 审查了[文档 PR #14](https://github.com/zyg2333/mini-ai-computing-platform/pull/14) 修订前的 22 个提交，结论为无合入阻塞。B 核对了 48 行验证记录、8 个 OpenAPI 操作、前端调用和三条核心流程，按名运行了 63 个 Go 测试，并执行全量 Go 竞态测试和生成类型比对。GitHub 图表渲染、前端及浏览器测试、离线重放由 A 补验。

[首次 PR CI](https://github.com/zyg2333/mini-ai-computing-platform/actions/runs/50744258117) 通过，覆盖文档修复、Job YAML 一致性、冒烟、浏览器、镜像构建和容器重建后的卷持久化。该次运行早于本次工单记录提交。

- 完成声明。逐行核对 README 的 10 条交付声明和[验证对照表](../../../docs/verification.md)的 48 行，含已撤销的 REQ-020 和 REQ-021 的 8 行。核对了命令、测试断言、既有实验和人工记录、限制及 GitHub 合入记录。表中 63 个不同的 Go 测试均以 `go test -race -count=1` 按名运行通过。重启认领与外部删除的入口补充见 [03](03-readme-core-logic-guide.md#07-复核)。REQ-021 保持“已完成，有已知限制”。kind 使用模拟 GPU，同名认领用数据库状态注入，未在创建与记录 UID 之间真实中断，人工 PATCH 未实测。
- 契约。比对 OpenAPI 的 8 个操作和 Go 路由、请求校验、响应及前端调用。健康检查由冒烟脚本访问，控制台调用其余 7 个操作。核对了筛选分页、整数申请量、两种资源视图、可空字段、错误码以及取消的 200、202、409 与 `changed`。未发现需修改的接口差异。
- 核心流程。沿调度器、服务、存储与集群 worker 核对导读的 9 个函数和 14 个测试。非测试代码中只有可行性验证命令调用 `Reconcile`。模拟模式的事件顺序、锁外创建期间取消、外部删除后的回写条件及原实现者归因见 [04](04-public-docs-cleanup.md#07-复核)。
- 图文。对照领域状态表，在 PR 页面用 Chromium 核实两张图的 6 条和 8 条转换，终态字重 700、描边 3px，两条注释完整。两处大任务最长等待均为 241.412、201.075、133.608 秒，与基准一致。需求 §6 锚点正确，版本链接只核对目标地址。复算 AI 记录为 73 + 42 条，交叉 51 条、自查 64 条。两张截图均显示 `dev`，详情图中 A 仍在运行，仅它的 4 个槽位有联动描边。

### 内部审查与回归

首轮内部审查针对 `733c597`，规范审查无发现。规格审查两项均成立，已在 `878be4a` 修复。

- 实现者 A，发现者 A。架构修订把 `execution.observedAt` 的更新限定为 Pod 阶段或节点变化。对照 `RecordJob`、`RecordPod` 与 `RecordJobResult`，补充首次记录 UID 和回写结果也更新时间。`TestDispatchRecoversFromRolledBackJobClaim`、`TestPodObservationFollowsRecordedJobAndWritesOnlyChanges` 通过。
- 实现者 A，发现者 A。指南修订漏写结果回写的 RUNNING 前提。已明确进入取消中后即使观测到成功或失败也继续取消。`TestObserverRestartDuringCancellation` 通过。

本地 `make check` 通过，生成类型无差异。临时目录构建后，`scripts/smoke.sh`、`make demo` 的六个场景及碎片示例、`scripts/e2e.sh` 均通过。`make bench-sched` 与留存报告逐字节一致。Job 实验 022 三项离线核对通过。派发 006、重启 009 原始记录核对通过。沙箱内重启 009 有一项反例重放未捕获到子进程输出，沙箱外派发 006 的 9 项和重启 008、009 各 117 项重放均通过，原始记录未改动。按规格未新增自动化测试。

### B 终审后的处理

- 实现者 B（02）和 A（03、05），发现者 B（S-1）。按项目作者确认的工具归属，早期独立审查的发现者分别补为 A、B、B。A 获准代修 B 的文字。逐条记录见 [02](02-readme-domain-model-and-state-machines.md#07-独立终审)、[03](03-readme-core-logic-guide.md#07-独立终审) 和 [05](05-ai-usage-later-stage-cases.md#07-独立终审)。
- 实现者 A，发现者 B（S-2）。补充 03、04、05 的改动范围及修复提交，补记本票首轮内部审查的受审和修复提交。按项目作者要求，供外部审查的起止 SHA 只在对话中提供。
- 实现者 A，发现者 B（S-3、P-3）。补齐 REQ-021 的 6 个行号和辅助函数说明，修订 K 模式排队原因的容量来源。见 [03](03-readme-core-logic-guide.md#07-独立终审)。
- 实现者 A，发现者 B（S-4 与 P-1 为同一项、S-6、P-2）。恢复 Windows 指引，区分重启场景与金标准编号，说明首图的 `dev` 版本。见 [04](04-public-docs-cleanup.md#07-独立终审) 和 [06](06-retake-console-screenshots.md#07-独立终审)。
- 实现者 B，发现者 B（P-4，建议）。核实重启对账在 [PR #12](https://github.com/zyg2333/mini-ai-computing-platform/pull/12) 合入，A 已在 README 的核心改动入口补上该链接。
- 实现者 B（02）和 A（04、07），发现者 B（S-5，建议）。各处分别承担状态图说明、操作指引和证据边界，已核对一致性，按建议不在本次重构。实现者 B，发现者 B（S-7，建议）。保留原提交历史，见 02 的记录。

以上文档修复在 `b6eaaca`。内部规范审查无发现。内部规格审查发现 1 项（实现者 B，发现者 A），02 的 README 修复和工单验证记录修正分属两个提交，已在 `1a7ad93` 区分。修复前的临时核对检出 6 个缺失行号及归因、说明缺口，修复后全部通过。定向 Go 竞态测试、前端类型检查、重启 009 离线核对和完整 `make check` 通过，含 112 个前端测试和 34 个 Node.js 测试。

### 留给后续工单

- 票 08：在全新克隆中检出下方的候选提交 A。07 对派发 006 和重启 008、009 只做了离线复核，08 仍需在候选提交上重新建群实测。

### 合入与关闭

[PR #14](https://github.com/zyg2333/mini-ai-computing-platform/pull/14) 汇集了 02–06 的文档、截图和 07 的终审修复。[最终 PR 检查](https://github.com/zyg2333/mini-ai-computing-platform/actions/runs/50748676517)通过，日志确认 `internal/jobmanifest` 的 Job YAML 一致性测试通过。该 PR 于 2026-12-21 07:13 UTC 合入 `main`，合入后的文件与通过检查的 PR 版本完全一致。

候选提交 A 为 [`bdfc5032608097e9fc487c0493289bfd58644e0d`](https://github.com/zyg2333/mini-ai-computing-platform/commit/bdfc5032608097e9fc487c0493289bfd58644e0d)。该提交的 [`main` 推送 CI](https://github.com/zyg2333/mini-ai-computing-platform/actions/runs/50749361244) 全部通过，覆盖 `make check`、冒烟、浏览器测试、镜像构建和容器重建后的持久化验证。已将候选提交同步至 [08](08-clean-reproduction-and-evidence.md#comments)。
