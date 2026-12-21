# 09: 打标签、标签复核、发布 Release 并冻结

**What to build:** 评审人拿到仓库链接和 `v1.0.0` 的 Release 链接后，检出标签重新构建，看到的版本就是 `v1.0.0`。Release 正文在一分钟内说清看什么、怎么跑、缺什么，且不附二进制。提交材料后 `main` 冻结，评审期间看到的就是交付版本。

**Blocked by:** 08

**Status:** ready-for-agent

规格：`.scratch/final-delivery/spec.md`（Implementation Decisions「发布」；验收例 12、17；用户故事 46、47、52–54）

- [ ] 打标签前复核证据提交 B：07 的终审发生在 B 之前，所以要单独核对新增的证据文档、截图和 README 引用，链接能打开，引用的命令和运行编号与证据一致
- [ ] 推送标签前请开发者确认。确认最终的 A 到 B 只有文档和图片差异、B 的 CI 为绿后，在 B 上创建并推送注释标签 `v1.0.0`
- [ ] 标签复核：在干净克隆中检出 `v1.0.0`，先 `make deps` 再 `make run`，顶栏显示 `v1.0.0` 且不带 `-dirty`，核对后停止服务；再原样执行 README 的 Docker 快速开始（同一端口）；核对核心逻辑导读的入口都存在；验证对照表的 CI 链接能打开并对应 B 的 push CI
- [ ] 标签复核失败时暂停发布：开修复 PR，按重跑规则复核，删除远端与本地的 `v1.0.0`，在新的证据提交上重新打标签，再从标签复核做起
- [ ] 发布 Release 前请开发者确认。正文分四段：评审范围（五项必做加 Kubernetes 执行模式，以及它对应原题方向 A、C 中的哪些问题）、复现入口、3–5 条主要限制、相对 `v0.1.0` 的变化。不附任何二进制，不使用内部代号
- [ ] 发布后核对 Release 属性：标签、提交、无附件、四段齐全
- [ ] 交给评审方的材料为仓库链接加 Release 链接；提交后冻结 `main`，评审结束前新开发只在功能分支进行
- [ ] 审查发现按 `agent-prompts.md` 第 6 节追加到本票 Comments，逐条写明实现者和发现者（A、B、C）

发布后的本地收尾（不阻塞验收）：更新访谈手册和阶段索引中第 10 阶段的状态，这两个文件在 Git 忽略的 `.local/notes/` 中。

## Comments

- 来自 03：检出 `v1.0.0` 后，人工核对导读六行的全部 9 个函数及链接落点。最后两行分别有 2 个和 3 个入口，表下的 `Reconcile` 只用于可行性验证。
- 来自 04：推送标签后打开验证对照表「如何查 CI 结果」中的 `v1.0.0` 提交历史，核对首条提交与证据提交 B 一致，再确认对应的是 `main` 的 `push` CI。Docker 顶栏只反映构建参数，标签版本另用干净检出后的 `make run` 核对。
- 来自 08：以 [证据提交 B `20364b0e6aa06b0e90653b3d843d3e732469854f`](https://github.com/zyg2333/mini-ai-computing-platform/commit/20364b0e6aa06b0e90653b3d843d3e732469854f) 为标签目标，工单记录另在 `chore/final-delivery`。打标签前复核 [A 到 B 的三处文件差异](https://github.com/zyg2333/mini-ai-computing-platform/compare/bdfc5032608097e9fc487c0493289bfd58644e0d...20364b0e6aa06b0e90653b3d843d3e732469854f)、[B 的主干推送 CI](https://github.com/zyg2333/mini-ai-computing-platform/actions/runs/50755291312)、[README 截图和链接](../../../README.md#本机-kubernetes-模式)及[复现记录](../../../docs/evidence/final-delivery.md#归档与离线核对)中的命令。派发运行 `20261221012913`，重启运行 `20261221013553`，按原路径归档。截图中的 `dev` 和 Docker 参数传入的 `v1.0.0` 都不验证标签版本。推送标签和发布 Release 前分别请开发者确认。
