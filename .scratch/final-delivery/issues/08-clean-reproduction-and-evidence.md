# 08: 干净环境复现、kind 复验与证据提交

**What to build:** 评审人能看到候选提交在全新克隆和临时缓存下按 README 复现的记录，包括构建、全量检查、三次独立演示、Docker 持久化和调度基准，以及在从零创建的 kind 集群上复跑派发与重启实测的结果。复验因环境问题失败时，记录如实写明“本次未复验”。证据作为纯文档的证据提交 B 合入。

**Blocked by:** 07

**Status:** resolved

规格：`.scratch/final-delivery/spec.md`（Implementation Decisions「复现」「发布」中的候选提交 A、证据提交 B 与重跑规则；验收例 10、11；用户故事 48–51）

- [x] 在同一台 WSL2 机器的临时目录中新克隆候选提交 A，GOCACHE、GOMODCACHE、npm cache 使用临时目录，Docker 命名卷使用新名称，用 `v0.1.0` 对照
- [x] 按规格的复现清单逐项执行，各命令退出码为 0：依赖、全量检查、冒烟、浏览器测试、三次独立演示（每次新空库）、Docker 照抄 README 构建并重建容器后按原 ID 查回任务、调度基准与证据对照、入口层内部代号检索、导读入口核对
- [x] 版本按规格的版本判据表分构建路径核对：本地构建与 `git describe` 一致且不带 `-dirty`；Docker 显示构建参数传入的版本；kind 脚本启动的平台显示 `dev` 属于正常
- [x] 按 README 从零创建专用 kind 集群，派发与重启两项实测各跑一次，结果按 kind 判定表处理：
  - 产品行为或核对器断言失败：不得进入打标签
  - 故障原因无法确认：不得进入打标签
  - 确认属于环境问题且排查超过 30 分钟：标记“本次未复验”，允许没有真实截图
- [x] 真实 K 模式截图在派发实测运行期间采集：脚本打印网址后，在 `success` 任务处于 Pod Running 时截图，画面同时出现已放行和 Pod Running，说明注明对应 SHA。派发脚本退出时会停掉平台，重启实测的平台不提供页面，所以不能事后补拍。两项实测都通过后，截图才纳入正式证据
- [x] 清理临时克隆前，把 kind 原始输出原样归档到长期工作区的同一路径，保留运行编号，并核验证据引用和离线重放入口；非 kind 的原始输出放在长期工作区的 `.local/reports/final-delivery/`
- [x] 复现中发现问题时，开修复 PR，合入后以新的合入提交为 A，按重跑规则重跑：可能影响 K 模式行为的后端改动要重跑 kind
- [x] 新增 `docs/evidence/final-delivery.md`，逐项写明实际测试的 SHA、环境、命令、观察结果和未验证项；沿用旧 SHA 的证据要满足重跑规则
- [x] 证据提交 B 只包含证据文档、真实 K 模式截图和 README 中引用它们的文字，包括「支持的环境」中“复现只在单台 Linux/WSL2 机器的新克隆中完成”的结论；最终的 A 到 B 只有文档和图片差异，B 的 CI 为绿
- [x] 审查发现按 `agent-prompts.md` 第 6 节追加到本票 Comments，逐条写明实现者和发现者（A、B、C）

## Comments

- 来自 03：在候选提交的干净克隆中，人工核对导读六行的 9 个函数和对应测试，确认源码链接的行号仍指向目标。按清单分别运行两项 kind 实测，工单 03 只离线核对了已有记录。
- 来自 04：干净复现后在证据提交 B 的 README「支持的环境」补充“复现只在单台 Linux/WSL2 机器的新克隆中完成”，保留 macOS 未验证。Docker 顶栏的 `v1.0.0` 来自构建参数。新证据首次引用运行编号时说明实验和原始输出目录。入口层检索时，Kubernetes 设计说明检查到「0. 读法与环境」之前。
- 来自 07：在全新克隆中检出候选提交 A [`bdfc5032608097e9fc487c0493289bfd58644e0d`](https://github.com/zyg2333/mini-ai-computing-platform/commit/bdfc5032608097e9fc487c0493289bfd58644e0d)。这是 [PR #14](https://github.com/zyg2333/mini-ai-computing-platform/pull/14) 的合入提交，已通过 [`main` 推送 CI](https://github.com/zyg2333/mini-ai-computing-platform/actions/runs/50749361244)。07 对派发 006 和重启 008、009 只做了离线复核，08 仍需在候选提交上重新建群实测。

### 实现与验收

实现者 A。2026-12-21 从 GitHub 新克隆并检出 07 给出的候选 A，使用独立的 Go 构建缓存、模块缓存、npm 缓存和 Docker 卷。具体命令、环境、原始记录位置及边界见[复现记录](../../../docs/evidence/final-delivery.md)。

- `make deps`、`make check`、`make smoke`、`npm --prefix web run e2e:install`、`make e2e` 均通过。安装步骤首次缺少 sudo 交互终端，由项目作者在同一环境重试成功。端口占用与本机代理问题分别通过等待进程退出和回环直连解决。未发现需开修复 PR 的产品缺陷，候选 A 未更换。
- 三个空库分别完成表单走查、六场景和资源碎片演示。Docker 重建后按原 ID 查回任务 B，详情逐字节一致。基准与留存报告一致。入口层检索 0 处，导读 9 个函数和 14 个测试行号正确，14 项按名竞态测试通过。
- 从零建立专用集群，派发和重启各实测一次，两个脚本均退出 0。派发期间在 `success` 行同时看到“已放行”和“Pod Running”，两项通过后才收录[截图](../../../docs/images/kubernetes-running.png)。派发与重启分别原样归档 46 和 60 个文件。清理临时克隆后再按文档离线核对，9 项和 117 项重放均通过。已清理本次集群、镜像、容器、卷及临时缓存。

### 内部审查与修复

A 对 `089b7fe` 做了规范和规格两项内部审查。规范审查无发现。下面的修订均在 `f97f117`，两个维度复核通过。B、C 未参与本次内部审查。

- 实现者 A，发现者 A（规格）。对照规格「内部代号」发现检索命令首次出现阶段编号时未解释含义。已在命令前解释两个阶段编号和未记录 UID 的删除中同名 Job，复查入口层仍为 0 处。
- 实现者 A，发现者 A（追溯性建议，已采纳）。超时和取消表格漏列计时起点、额度和首次终态轮询的来源。已补 `deadline.start.json`、`FAILED.quota.json`、`poll.jsonl` 第 351 行。复算超时 124.866 秒、剩余额度 3，首次看到已取消耗时 6.711 秒。派发核对器通过。
- 实现者 A，发现者 A（自查）。演示说明误写为从另一终端执行。已按实际操作注明用 Playwright 逐步操作 Chromium，后两轮在浏览器保持打开时调用脚本，三份页面输出各自符合对应场景的预期。

### 合入与交接

[PR #15](https://github.com/zyg2333/mini-ai-computing-platform/pull/15) 从候选 A 单独分支，经 [PR CI](https://github.com/zyg2333/mini-ai-computing-platform/actions/runs/50754538838) 通过后压缩合入 `main`。合入提交的父提交是 A，文件树与通过检查的 PR 版本一致。只改 README、复现记录和真实截图。合入后的推送 CI 全部通过。

- 票 09：以 [证据提交 B `20364b0e6aa06b0e90653b3d843d3e732469854f`](https://github.com/zyg2333/mini-ai-computing-platform/commit/20364b0e6aa06b0e90653b3d843d3e732469854f) 为标签目标，工单记录另在 `chore/final-delivery`。打标签前复核 [A 到 B 的三处文件差异](https://github.com/zyg2333/mini-ai-computing-platform/compare/bdfc5032608097e9fc487c0493289bfd58644e0d...20364b0e6aa06b0e90653b3d843d3e732469854f)、[B 的主干推送 CI](https://github.com/zyg2333/mini-ai-computing-platform/actions/runs/50755291312)、[README 截图和链接](../../../README.md#本机-kubernetes-模式)及[复现记录](../../../docs/evidence/final-delivery.md#归档与离线核对)中的命令。派发运行 `20261221012913`，重启运行 `20261221013553`，按原路径归档。截图中的 `dev` 和 Docker 参数传入的 `v1.0.0` 都不验证标签版本。推送标签和发布 Release 前分别请开发者确认。
