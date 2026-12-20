# 08: 整体验收、合入与基线标签

**What to build:** 07 的全部材料合入 `main`、CI 为绿之后，留下一个可以回退的模拟基线：注释标签 `v0.1.0`，不发布 Release。检出这个标签，就能按 README 用 Docker 或本地工具链复现。验收分三个阶段：合入前、打标签前、打标签后。如果有票因超时被砍，按收缩规则记为未完成并转交 10，不算作验收通过，对应的检查也随之跳过。

**Blocked by:** 01、02、03、04、05、06、07（被收缩的票按规格记为未完成后，不再阻塞本票）

**Status:** resolved

规格：`.scratch/baseline-release/spec.md`（范围与收缩顺序、版本与合入、交付顺序第 8 步、文档同步；验收例 1、2、3、4、8、11；用户故事 32–34、40）

**合入前**

- [x] 跨票核对：重做验收例 1、2，覆盖实际交付的对外文档（README、使用指南，以及已交付的 Kubernetes 摘要和 AI 使用说明）。所有链接都能打开，内部代号检索无命中，完成度表的状态与实际交付一致
- [x] 核对规格“文档同步”一节中属于已交付票的项都已落实；需求 §6 和领域词表不变
- [x] 若有票被收缩：README 已知限制写明原因、风险和下一步；对应的验收例、关联需求和上游事项连同原判据，记入规格 Further Notes 和访谈手册 10 小节；跳过本票中依赖被砍交付物的检查（不适用，01–07 均已交付）
- [x] 确认合入前的最低条件：验收例 1、2、9 通过
- [x] 按仓库 PR 模板起草 PR 正文，写明改动、关联需求、实际执行的验证和已知局限；没有证据的项标为未确认
- [x] PR 的 CI 为绿。若 06 已交付：记录容器冒烟的实测总耗时；耗时接近上限时调高上限；核对首页比对的前提是否成立，不成立时按规格的备选判据修改后再跑一次。结果追加到 Comments

**打标签前**

- [x] PR 合入后，`main` 上合入提交的 push CI 为绿
- [x] 经开发者确认后，在合入提交上创建并推送注释标签 `v0.1.0`，不发布 GitHub Release

**打标签后**（在工作区之外新建一个干净克隆检出 `v0.1.0`，先完成版本核对，再修改本票 Comments，以免工作树变脏后版本带上 `-dirty`）

- [x] 验收例 11：`v0.1.0` 是注释标签，指向 CI 为绿的合入提交，GitHub 上没有对应 Release。在干净克隆中依次运行 `make deps`、`make build`、`make run`，顶栏显示 `v0.1.0`
- [x] 验收例 3（03 未被收缩时）：在干净克隆中原样复制 README 里的 Docker 命令，`/healthz` 返回 200，顶栏显示 `v0.1.0`；提交一个任务后删除并重建容器，任务仍在
- [x] 验收例 8（05 未被收缩时）：表头的两个链接都能打开，并能按表头写的方法找到 `v0.1.0` 提交在 `main` 上的 push 运行，结果为成功；在 `v0.1.0` 上重新逐个核对表中的测试位置，覆盖 06、07 后来补上的行
- [x] 以上都通过，基线才算成立。验收例 11 不通过时，修复后经开发者确认，删除远端标签再重新创建
- [x] 按「需求或场景 → 证据 → 结果 → 缺口」汇总验收结果，追加到本票 Comments
- [x] 清理本次验收产生的临时克隆、容器和卷

## Comments

- 来自 03：本次仅在实现提交上传入示例版本预演。打标签后仍需在干净克隆检出 `v0.1.0`，原样执行 README 两条 Docker 命令完成验收例 3。先确认端口 8080、容器名 `mini-ai` 和卷名 `mini-ai-data` 可用，重建时保留该卷，等健康检查恢复 200 后按原任务 ID 核对，结束时只清理本次资源。
- 来自 05：验收例 8 在打标签后用 `v0.1.0` 内的 `docs/verification.md` 复核全部测试位置，包括 06、07 新增行。打开表头两个链接，记录提交页是否显示 CI 状态，并按标签指向的提交查找 `main` 上的 push CI，确认成功。结果追加到本票 Comments。
- 来自 06：合入前确认 PR CI 为绿，记录整个作业及 `make image`、`make smoke-image` 各自耗时。总时长接近 10 分钟时调高上限。核实 CI 中首页能否与 `web/dist/index.html` 逐字节比对。若同一提交的两份构建产物确实不一致，按规格改查应用根节点并复跑，在 Comments 记录原因和结果。
- 来自 07：合入前核对 README“普通开发环境复现”已标为“已完成”，演示脚本入口及使用指南链接可打开。打标签后按验收例 8 核对验证对照表新增的六场景与碎片示例两行，确认标签内有 `scripts/demo.mjs` 和 `make demo`，两行均为人工演示，不计入 CI。

### 2026-12-20 合入前本地验收

对照 `main` 的 `b30c8ca` 核对功能分支至 `2e4182f`。01–07 均已交付，无收缩、转交或跳过项。**验收例 1、2、9 通过，PR CI 尚未验证。** [PR 正文草稿](../pr.md)按[仓库模板](../../../.github/pull_request_template.md)区分本地已验证、未验证和已知局限。

| 需求或场景 | 证据与结果 | 尚待确认 |
|---|---|---|
| 01、例 1，REQ-009、010、017 | 按规格的原题清单与需求 §7 复核 [README 完成度表](../../../README.md#交付完成度) 的 10 行、29 处入口。9 项已完成，只有 Kubernetes 执行模式进行中。普通开发环境复现已含 Docker、本地工具链、演示和指南。对照原 README 确认走查和配置保留，查看两张截图，主界面为 A、B 运行和 C 因总量不足排队。 | 无 |
| 01、02、04、例 2 | 检索 README、使用指南、Kubernetes 的“摘要”节及 AI 使用说明，未发现阶段编号、阶段名、“门禁”或路线代号。区分了 REQ/AC 编号、链接路径、提交哈希和数值。README 的集群执行、SQLite 读延迟、基准边界和运行环境四项均含原因、风险、下一步。 | 无 |
| 02、例 9，REQ-011 | 通读 [AI 使用说明](../../../docs/ai-usage.md)，三组产品与模型、开发者分工、协助范围、四个真实问题、植入缺陷专节、五类核验及记录局限齐全。核对 `965f414` → PR #4（`420a12e`）、`679b94c` → `b9a5587`、可空字段修复 `8349519` 和删除保护计时复测记录。无 `.local/` 引用。 | 无 |
| 03、06、例 3、4，REQ-015、017 | 核对 README 两条 Docker 命令、03 的预演与 06 的反例。工作流在 E2E 后运行镜像构建和冒烟，`make check` 不依赖 Docker。本次本地重建与持久化结果见下。 | 例 4 等 PR CI，例 3 等标签 |
| 04、例 10，REQ-008 | [摘要](../../../docs/k8s-design.md#摘要)五问与正文在字段映射、数量调度、Pending 排查、状态获取和额度放行上相符。分工图注明派发与回写进行中，kind 未分配真实设备。独立示例可定位，`TestDesignDocEmbedsStandaloneGolden` 通过。 | 本次未复跑 kind 实验 |
| 05、例 8，REQ-019 | [验证对照表](../../../docs/verification.md) 41 行、6 列，覆盖 REQ-001 至 REQ-019、已撤销的 REQ-020 和进行中的 REQ-021。61 处测试位置可定位，含 45 处 Go 函数引用。容器冒烟单列，两行演示均为人工，浏览器覆盖 AC-01 至 AC-04 及申请 0 个 GPU。 | 标签内重核所有位置、表头两链接和对应的主干 push CI |
| 07、例 5–7，REQ-007、017 | 默认演示 16 步与预期一致。独立空库同步演示、碎片示例和四种拒绝情形均复测通过，实测见下。 | 无 |

**链接与文档同步**

- 四份对外材料共 92 处仓库内引用（含 42 处锚点），逐项核对 Git 跟踪文件与目标标题。12 个 GitHub 地址均返回 200，主干提交历史最初用 curl 得到 429，后用未登录的 Chromium 打开原链接，页面显示 `b30c8ca`。在临时克隆运行 `make run` 和 `make dev-web` 后，`curl --noproxy '*'` 访问 8080 的 `/`、`/healthz`、`/api/system`、`/api/tasks`、`/api/cluster` 及 5173 的 `/` 均为 200。
- 对照 `git diff main...HEAD`，架构 §1 保留静态资源打包待定，§5 写明容器沿用静态目录、容器冒烟和演示。目录规划 §2 已列 Dockerfile、指南、图片与容器冒烟。四份证据只增加编号说明。`docs/requirements.md`（含 §6）、`GLOSSARY.md`、业务代码与契约无差异。

**本地复跑**

- WSL2 linux/amd64，Go 1.27.5、Node.js 24.14.1、Docker Engine 29.10.2。在仓库外用 `git clone --no-hardlinks --single-branch --no-tags` 克隆当前分支。`npm_config_audit=false npm_config_offline=true make deps` 使用本机缓存，Chromium 已安装。`make run` 顶栏显示 `2e4182f` 和 `schema v1`，默认全局空闲 6。
- `GOFLAGS=-count=1 make check` 通过，含静态与类型检查、Go 竞态测试、89 项前端测试、24 项脚本测试、E2E 启动脚本中断检查，重新生成的类型无差异。`go test -race -count=1 ./internal/httpapi ./internal/jobmanifest`、`make smoke`、`make e2e` 均通过。`make bench-sched` 输出与留存报告逐字节相同（9,243 字节）。
- `make image` 用时 14.969 秒（依赖与前端构建命中缓存），`http_proxy=http://127.0.0.1:1 no_proxy= NO_PROXY= make smoke-image` 用时 3.306 秒。两次健康检查、系统信息和首页均为 200，版本 `2e4182f`，首页与本地 `web/dist/index.html` 逐字节一致。提交返回 201，停止后容器退出码 0，删除并同卷重建后查询 `181e4901-f998-4526-adac-c07a07f0c2fd` 返回 200 且 ID 一致。按 `mini-ai.smoke` 标签查容器和卷均为空，本次镜像已清理。
- `http_proxy=http://127.0.0.1:1 HTTP_PROXY=http://127.0.0.1:1 no_proxy= NO_PROXY= NODE_USE_ENV_PROXY=1 make demo` 退出 0，六场景 10 步和碎片 6 步均打印预期与实际，专用临时目录为空，无残留平台进程。AC-05 的 `changed` 依次为 false、true、false，AC-06 为 400 `INVALID_ARGUMENT` 和两次 404 `TASK_NOT_FOUND`。
- 用 `.local/bin/platform --web-dir web/dist --addr 127.0.0.1:0 --db "$dir/platform.db"` 启动独立空库，按日志地址运行 `node scripts/demo.mjs --url "$url"`。首次 Playwright 定位器在 5 秒超时，另起空库按浏览器帧观察，脚本退出 0 后 4.908 秒自动显示空闲 4、A 已完成、B 在 node-b 槽位 0–1 运行、C 已取消。另起空库加 `--scenario fragmented` 退出 0，X 因碎片排队，全局空闲 4、单节点最多空闲 2。复用非空库及分别配置 `--nodes node-a:2,node-b:2`、`--queue-policy strict-fifo`、`--placement first-fit` 均说明原因并退出 1，各次执行前后的任务列表与集群响应逐字节相同。

**未验证**　没有 PR 运行记录。仍需确认 PR CI 为绿，记录作业及两个镜像步骤实耗，判断是否接近 10 分钟并核对 CI 首页比对前提。保留当前时限与逐字节判据。合入后的 push CI、标签与标签后验收均未执行。

### 2026-12-20 分支审查与复测

- 以 `main`（`b30c8ca`）为基点，审查至 `04b1f43` 的全部 29 个提交和 29 个变更文件，另查未跟踪文件。规范审查没有硬性违规，指出演示脚本重复判断响应类型。规格审查发现脚本只比较任务状态、放置和排队原因等字段，可能漏报重复操作改写结束时间或非法请求追加事件。
- `5e5a51f` 合并响应处理分支，将完成与取消的返回任务同列表中的完整任务核对。AC-05 重复操作和 AC-06 非法请求前后均比较列表、集群与含事件的任务详情。两个审查方向复核通过。脚本仍只用于人工演示，未改业务代码或新增测试文件。
- `node --check scripts/demo.mjs` 与 TypeScript `--checkJs` 通过。只在送入 `node --input-type=module` 的脚本副本中，分别改动重复完成响应的 `endedAt` 和零 GPU 请求后详情中的 `events`，两次均在对应步骤显示差异并退出 1，无临时平台残留。
- 首次定位器超时后，三个新空库的逐帧观测分别耗时 4.908、4.911、4.904 秒。换用修复后的脚本复测例 5–7，代理环境下 16 步通过，浏览器 4.874 秒后显示预期状态。独立碎片示例通过，四种拒绝均退出 1，任务与集群响应保持不变。
- 在 `5e5a51f` 的新临时克隆中再次执行 `make deps`（使用 npm 缓存）、`GOFLAGS=-count=1 make check`、`make smoke`、`make e2e` 和带无效代理的 `make demo`，均通过。核对 PR 草稿四个标题与模板一致，检查本票新增链接及 Git 忽略项。已清理两份临时克隆和本次临时数据，仓库内没有新增忽略文件。PR CI 仍待验证。

### 2026-12-20 合入前 PR CI 验收

**验收例 4 通过，合入前检查已完成。** [PR #8](https://github.com/zyg2333/mini-ai-computing-platform/pull/8) 从 `chore/baseline-release`（`e6a5441`）指向 `main`（`b30c8ca`）。[CI #16](https://github.com/zyg2333/mini-ai-computing-platform/actions/runs/50640037632) 由 `pull_request` 触发，第 1 次运行成功，工作流总耗时 3 分 36 秒。运行的 `head_sha` 与 PR 最新提交一致，GitHub 返回的测试合并提交 `f321a4f` 与 `e6a5441` 的文件树相同。

按 [check 作业](https://github.com/zyg2333/mini-ai-computing-platform/actions/runs/50640037632/job/156257932268)和 [Actions API 步骤记录](https://api.github.com/repos/zyg2333/mini-ai-computing-platform/actions/jobs/156257932268)核对，以下时间均为 UTC，全部步骤均为 `success`。

| 作业或步骤 | 开始 | 结束 | 耗时 |
|---|---|---|---|
| `check` 作业 | 14:52:33 | 14:56:02 | 3 分 29 秒 |
| 第 10 步 `make image` | 14:55:10 | 14:55:58 | 48 秒 |
| 第 11 步 `make smoke-image` | 14:55:58 | 14:56:00 | 2 秒 |

- `make check`、`make smoke`、`make e2e` 均通过。镜像构建和容器冒烟合计 50 秒，整个作业距[10 分钟上限](https://github.com/zyg2333/mini-ai-computing-platform/blob/e6a544132ab9da9888950f2b83070d81cdbeace3/.github/workflows/ci.yml#L15-L36)尚余 6 分 31 秒，保留现有上限。
- [Makefile](https://github.com/zyg2333/mini-ai-computing-platform/blob/e6a544132ab9da9888950f2b83070d81cdbeace3/Makefile#L65-L70) 在 `make smoke` 时构建前端，向容器冒烟传入同一工作区的 `web/dist/index.html`。[冒烟脚本](https://github.com/zyg2333/mini-ai-computing-platform/blob/e6a544132ab9da9888950f2b83070d81cdbeace3/scripts/smoke-image.sh#L79-L106) 在首页返回 200 后强制执行 `cmp`，差异会使步骤失败。第 11 步成功，确认本次 CI 首页逐字节一致，无需改用应用根节点判据或复跑。
- 该步骤还强制检查健康状态、系统信息、版本、提交任务、停止后容器退出码 0 及同卷重建后按原 ID 查回任务。[退出清理](https://github.com/zyg2333/mini-ai-computing-platform/blob/e6a544132ab9da9888950f2b83070d81cdbeace3/scripts/smoke-image.sh#L16-L39)删除容器或卷失败也会使步骤失败。公开 API 下载运行及作业原始日志均返回 403，以上依据步骤结果与对应提交的强制检查确认，未独立查看运行器清理后的资源清单。
- 本次结果仅适用于 PR #8 的 `e6a5441`。若合入前更新分支，需核对新提交的 CI。合入提交的 `main` push CI、标签及标签后验收仍待执行。

### 2026-12-20 打标签前核对 main 的 push CI

**[PR #8](https://github.com/zyg2333/mini-ai-computing-platform/pull/8) 的合入提交 [`ebf075a`](https://github.com/zyg2333/mini-ai-computing-platform/commit/ebf075a4216c3a7b2cbc550e4d5c57659bc8e969) 已通过 [CI #17](https://github.com/zyg2333/mini-ai-computing-platform/actions/runs/50641837528)。** GitHub 记录合入时间为 15:09:09 UTC，父提交为 `b30c8ca` 和 `e6a5441`。核对时远程 `main`、PR 的 `mergeCommit`、本次运行的 `headSha` 及检出日志均指向 `ebf075a4216c3a7b2cbc550e4d5c57659bc8e969`。此前的 CI #16 对应合入前的 `pull_request` 事件。

- 用 `gh run list --workflow ci.yml --branch main --event push --commit ebf075a4216c3a7b2cbc550e4d5c57659bc8e969` 定位到运行 `50641837528`。第 1 次运行即为 `completed / success`，`gh run view 50641837528 --exit-status` 退出 0。
- [`check` 作业](https://github.com/zyg2333/mini-ai-computing-platform/actions/runs/50641837528/job/156263543809)于 15:09:19–15:13:04 UTC 运行，用时 3 分 45 秒。全部步骤成功，包括 `make check`（2 分 2 秒）、`make smoke`（4 秒）、`make e2e`（3 秒）、`make image`（49 秒）和 `make smoke-image`（1 秒）。
- 作业日志显示 89 项前端测试、24 项脚本测试和 1 项浏览器测试通过，生成类型无差异。本机冒烟收到 SIGTERM 后退出 0。容器冒烟中健康检查、系统信息和首页均返回 200，版本为 `ebf075a`。提交任务返回 201，停止后容器退出码为 0。同卷重建后按原 ID 查询返回 200，任务 ID 仍为 `c8787a17-048c-468f-b022-2107cca02055`。
- 本次仅确认合入提交的 push CI。创建及推送注释标签 `v0.1.0` 仍待开发者确认，打标签后验收尚未执行。

### 2026-12-20 推送注释标签与打标签后验收

**验收例 11、3 通过，例 8 未通过，基线尚未成立。** [标签内的验证对照表](https://github.com/zyg2333/mini-ai-computing-platform/blob/v0.1.0/docs/verification.md#L3)中，按标签名打开提交页的链接返回 404。合入提交的 CI 成功，无法通过该链接查看状态。保留已推送的标签。

经开发者确认，本地 `main` 从 `b30c8ca` 快进到 [PR #8 的合入提交 `ebf075a`](https://github.com/zyg2333/mini-ai-computing-platform/commit/ebf075a4216c3a7b2cbc550e4d5c57659bc8e969)，与 `origin/main` 一致。只推送了 `refs/tags/v0.1.0`，未发布 GitHub Release。在工作区外用 `git clone --branch v0.1.0 --single-branch https://github.com/zyg2333/mini-ai-computing-platform.git` 分别准备两个干净克隆，先完成版本核对，再更新本票。

| 需求或场景 | 证据 | 结果 | 缺口 |
|---|---|---|---|
| 例 11，标签与合入提交 | `git ls-remote origin` 与 GitHub Git API 均确认[注释标签对象](https://api.github.com/repos/zyg2333/mini-ai-computing-platform/git/tags/6d274665b21b30b7d06c0161edac22a89bb1f4db)为 `6d274665b21b30b7d06c0161edac22a89bb1f4db`，类型为 `tag`。`v0.1.0^{}` 与远端 `main` 均为 `ebf075a4216c3a7b2cbc550e4d5c57659bc8e969`。[CI #17](https://github.com/zyg2333/mini-ai-computing-platform/actions/runs/50641837528) 成功。用 `gh api --paginate repos/zyg2333/mini-ai-computing-platform/releases` 按标签名筛选，结果为 `[]`。 | 通过 | 无 |
| 例 11，本地工具链 | WSL2 Linux/amd64，Go 1.27.5、Node.js 24.14.1、npm 11.11.0。依次运行 `make deps`、`make build`、`make run`，健康检查返回 200，Chromium 顶栏显示「已连接 · 版本 v0.1.0 · schema v1」。运行前后 `git describe --tags --always --dirty` 均为 `v0.1.0`。 | 通过 | 未覆盖 macOS 和原生 Windows |
| 例 3，REQ-015、017 | Docker 29.10.2 下原样执行 [README](https://github.com/zyg2333/mini-ai-computing-platform/blob/v0.1.0/README.md) 的两条命令。两次启动就绪后 `/healthz` 都返回 200，`/api/system` 与浏览器顶栏都显示 `v0.1.0`。同卷重建后按原 ID 读回任务，详情见下。 | 通过 | 仅验证正常停止后重建 |
| 例 8，需求与测试位置 | 逐行复核 41 行、6 列，覆盖 REQ-001 至 REQ-019、已撤销的 REQ-020 和进行中的 REQ-021。79 处仓库内链接均可定位，含 19 处锚点。测试位置列共 61 处，其中 45 处 Go 函数引用逐一核对了文件和声明，另有 8 处脚本或前端测试、8 处文档或记录。 | 位置核对通过 | 无 |
| 例 8，表头链接与 CI | 在 Chromium 中从对照表点击 `/commit/v0.1.0` 得到 `404 Not Found`，直接访问和用 `curl` 复查结果相同。[Actions 的 main 列表](https://github.com/zyg2333/mini-ai-computing-platform/actions?query=branch%3Amain) 返回 200，显示 `ebf075a` 的 CI #17 成功。 | **未通过** | 两个表头链接仅一个可打开，无法从原提交页复制 SHA 或查看 CI 状态 |

- **容器重建**　按 README 执行 `docker build --build-arg VERSION=v0.1.0 -t mini-ai-computing-platform .` 和 `docker run -d --name mini-ai -p 127.0.0.1:8080:8080 -v mini-ai-data:/data mini-ai-computing-platform`。在浏览器中提交 `tag-demo`，申请 1 个 GPU，返回 201。停止并删除容器 `3a2418d09cfc`，保留 `mini-ai-data`，重复同一条启动命令得到 `8df5942f4138`。`GET /api/tasks/c28875aa-5085-4b15-be8e-ee20d3f94e67` 返回 200。提交响应中的全部任务字段一致，详情另含 `SUBMITTED`、`ADMITTED` 事件。页面仍显示 `RUNNING`、`node-b` 槽位 0。
- **06、07 与 CI 范围**　核对[容器冒烟行](https://github.com/zyg2333/mini-ai-computing-platform/blob/v0.1.0/docs/verification.md#L48)、[六场景演示](https://github.com/zyg2333/mini-ai-computing-platform/blob/v0.1.0/docs/verification.md#L23)和[碎片演示](https://github.com/zyg2333/mini-ai-computing-platform/blob/v0.1.0/docs/verification.md#L40)及各自的脚本、Makefile 和工作流。CI 在 `make image` 后执行 `make smoke-image`。两处 `make demo` 均标为人工。植入缺陷实验、基准报告生成、kind 实测和人工验收均有独立证据。
- **复查入口**　15:31 UTC 复查原链接仍为 404，GitHub 请求 ID 为 `880E:87AFF:10FED64:13E0802:6B27F4BE`。浏览器打开[标签提交历史](https://github.com/zyg2333/mini-ai-computing-platform/commits/v0.1.0)返回 200，首条为 `ebf075a`，可复制完整 SHA。用 `gh run list --workflow ci.yml --branch main --event push --commit "$(git rev-parse 'v0.1.0^{commit}')"` 查到运行 `50641837528`，其 `headSha` 与标签解析出的提交一致，结果为 `completed / success`，`gh run view 50641837528 --exit-status` 退出 0。该入口可用于复查，原表头链接仍需修复并复验。
- **清理**　两个容器停止后退出码均为 0。已移除本次创建的容器、卷、镜像和两个临时克隆，确认 8080 端口已释放，原工作区未增加忽略文件。

### 2026-12-20 PR #9 修复分支的 CI 验收

**[PR #9](https://github.com/zyg2333/mini-ai-computing-platform/pull/9) 的 [CI #18](https://github.com/zyg2333/mini-ai-computing-platform/actions/runs/50650563891) 首次运行通过。** `gh pr checks 9` 显示唯一的 [`check` 作业](https://github.com/zyg2333/mini-ai-computing-platform/actions/runs/50650563891/job/156290948867) 通过，`gh run view 50650563891 --exit-status` 退出 0。事件为 `pull_request`，运行的 `headSha` 与 `fix/baseline-ci-link` 的最新提交 [`b141039`](https://github.com/zyg2333/mini-ai-computing-platform/commit/b1410390f897c76dfcb57061d5b32c03553f8a6e) 一致。检出日志显示 GitHub 将该提交与 `main` 的 `ebf075a` 测试合并，运行器实际检出 `c877d986c989fa5f5ae51acd34b835642b432b92`。

- `check` 作业于 16:30:14–16:34:11 UTC 运行，耗时 3 分 57 秒，15 个步骤全部成功。`make check` 用时 2 分 17 秒，`make smoke` 5 秒，`make e2e` 3 秒，`make image` 48 秒，`make smoke-image` 1 秒。镜像构建和容器冒烟共 49 秒，作业未接近 10 分钟上限。
- 用 `gh run view 50650563891 --job 156290948867 --log` 核对日志。Go 竞态测试、89 项前端测试、24 项脚本测试和 1 项浏览器测试通过，生成类型无差异。本机冒烟的健康检查、系统信息和首页均返回 200，收到 SIGTERM 后退出 0。
- 容器冒烟中三个端点均返回 200，版本为 `c877d98`，[首页逐字节比对](https://github.com/zyg2333/mini-ai-computing-platform/blob/b1410390f897c76dfcb57061d5b32c03553f8a6e/scripts/smoke-image.sh#L79-L86)通过。提交任务返回 201，停止后容器退出码为 0。同卷重建后按原 ID 查询返回 200，任务 ID 仍为 `1ac2c8b6-c0aa-497c-9765-452155e8b1e2`。
- 本次只确认 PR #9 当前提交的 CI。合入后仍需核对新合入提交的 `main` push CI。现有 `v0.1.0` 仍指向 `ebf075a`，验收例 8 保持未通过。经开发者确认重建标签后，需在干净克隆中复验例 3、8、11。

### 2026-12-20 PR #9 合入后的 main push CI 验收

**[PR #9](https://github.com/zyg2333/mini-ai-computing-platform/pull/9) 的合入提交 [`f28b4b6`](https://github.com/zyg2333/mini-ai-computing-platform/commit/f28b4b619c01d0e80dfe7758da7898c45f9d7e51) 已通过 [CI #19](https://github.com/zyg2333/mini-ai-computing-platform/actions/runs/50652037847)。** GitHub 记录合入时间为 16:43:41 UTC。核对时，PR 的 `mergeCommit`、远端 `main`、运行的 `headSha` 和检出日志均为 `f28b4b619c01d0e80dfe7758da7898c45f9d7e51`。CI #18 对应合入前的 `pull_request`，本次 CI #19 由 `main` 上的 `push` 触发。

- 用 `gh run list --workflow ci.yml --branch main --event push --commit f28b4b619c01d0e80dfe7758da7898c45f9d7e51` 定位到运行 `50652037847`。第 1 次运行即为 `completed / success`，`gh run view 50652037847 --exit-status` 退出 0。
- [`check` 作业](https://github.com/zyg2333/mini-ai-computing-platform/actions/runs/50652037847/job/156295557401)于 16:43:51–16:47:48 UTC 运行，耗时 3 分 57 秒，15 个步骤全部成功。`make check` 用时 2 分 7 秒，`make smoke` 5 秒，`make e2e` 3 秒，`make image` 53 秒，`make smoke-image` 1 秒。
- 用 `gh run view 50652037847 --job 156295557401 --log` 核对日志。Go 竞态测试、89 项前端测试、24 项脚本测试和 1 项浏览器测试通过，生成类型无差异。本机冒烟的健康检查、系统信息和首页均返回 200，收到 SIGTERM 后退出 0。
- 容器冒烟的三个端点均返回 200，版本为 `f28b4b6`，[首页逐字节比对](https://github.com/zyg2333/mini-ai-computing-platform/blob/f28b4b619c01d0e80dfe7758da7898c45f9d7e51/scripts/smoke-image.sh#L79-L106)通过。提交任务返回 201，停止后容器退出码为 0。同卷重建后按原 ID 查询返回 200，任务 ID 仍为 `8fdcf51a-dd45-4e06-b00e-51cb48f7d24b`。
- [修复后的查询说明](https://github.com/zyg2333/mini-ai-computing-platform/blob/f28b4b619c01d0e80dfe7758da7898c45f9d7e51/docs/verification.md#L3)已进入 `main`。远端注释标签 `v0.1.0` 仍指向 `ebf075a`，验收例 8 和基线成立两项保持未完成。若后续经开发者确认重建标签，需在干净克隆中复验例 3、8、11。

### 2026-12-20 重建 v0.1.0 后复验例 3、8、11

**三项复验均通过，`v0.1.0` 模拟基线成立。** 经开发者确认，本地 `main` 快进到 [PR #9](https://github.com/zyg2333/mini-ai-computing-platform/pull/9) 的合入提交 [`f28b4b6`](https://github.com/zyg2333/mini-ai-computing-platform/commit/f28b4b619c01d0e80dfe7758da7898c45f9d7e51)。删除本地和远端原注释标签后，在该提交上重新创建并推送同名注释标签。此前的 404 记录对应[旧提交中的表头](https://github.com/zyg2333/mini-ai-computing-platform/blob/ebf075a4216c3a7b2cbc550e4d5c57659bc8e969/docs/verification.md#L3)，本轮验收对应[修复后的表头](https://github.com/zyg2333/mini-ai-computing-platform/blob/f28b4b619c01d0e80dfe7758da7898c45f9d7e51/docs/verification.md#L3)。

| 引用 | 注释标签对象 | 目标提交 |
|---|---|---|
| 原 `v0.1.0` | `6d274665b21b30b7d06c0161edac22a89bb1f4db` | `ebf075a4216c3a7b2cbc550e4d5c57659bc8e969` |
| 新 `v0.1.0` | [`a531c67fe87335b1a23e51787322dd53977cd0d7`](https://api.github.com/repos/zyg2333/mini-ai-computing-platform/git/tags/a531c67fe87335b1a23e51787322dd53977cd0d7) | `f28b4b619c01d0e80dfe7758da7898c45f9d7e51` |

在工作区外分别执行 `git clone --branch v0.1.0 --single-branch https://github.com/zyg2333/mini-ai-computing-platform.git`，新建两个独立克隆。两者初始工作树均干净，标签对象和检出提交都与上表新值一致。先核对版本，再更新本票。

| 需求或场景 | 证据 | 结果 | 缺口 |
|---|---|---|---|
| 例 3，REQ-015、017 | Docker 29.10.2 下原样执行 [README 的构建和启动命令](https://github.com/zyg2333/mini-ai-computing-platform/blob/f28b4b619c01d0e80dfe7758da7898c45f9d7e51/README.md#L31-L32)。两次启动后 `/healthz` 均返回 200，`/api/system` 与 Chromium 顶栏均显示 `v0.1.0`。同卷重建后任务及事件完整保留。 | 通过 | 仅覆盖正常停止后重建 |
| 例 8，REQ-019 | [标签提交历史](https://github.com/zyg2333/mini-ai-computing-platform/commits/v0.1.0)和 [Actions 的 main 列表](https://github.com/zyg2333/mini-ai-computing-platform/actions?query=branch%3Amain)均返回 200。首条提交为 `f28b4b6`，按前缀找到 [CI #19](https://github.com/zyg2333/mini-ai-computing-platform/actions/runs/50652037847)，核对完整 SHA 一致，分支为 `main`，事件为 `push`，结论为 `success`。逐行核对的测试位置均有效。 | 通过 | 首次验收的链接问题已修复 |
| 例 11，远端标签 | `git ls-remote` 和 GitHub Git API 均确认新引用类型为 `tag`，解析后的提交与远端 `main`、CI #19 的 `headSha` 一致。`gh run view 50652037847 --exit-status --verbose` 退出 0，15 个步骤全部成功。用 `gh api --paginate repos/zyg2333/mini-ai-computing-platform/releases` 按标签名筛选，结果为 `[]`。 | 通过 | 无 |
| 例 11，本地工具链 | WSL2 Linux/amd64，Go 1.27.5、Node.js 24.14.1、npm 11.11.0。依次执行 `make deps`、`make build`、`make run`，首页和健康检查返回 200。Chromium 161 顶栏显示「已连接 · 版本 v0.1.0 · schema v1」，运行前后 `git describe --tags --always --dirty` 均为 `v0.1.0`。 | 通过 | 未覆盖 macOS 和原生 Windows |

- **同卷重建**　通过页面提交 `pr9-retest`，申请 1 个 GPU，返回 201。停止并删除容器 `44e95ee7b0a3`，保留 `mini-ai-data`，重复同一条 `docker run` 命令得到 `36ace4f7836a`。重建前后 `GET /api/tasks/84d234c8-6204-4a32-a59e-96465c526a8f` 均返回 200，完整详情逐字段一致，包括 `SUBMITTED` 和 `ADMITTED` 事件。页面仍显示 `RUNNING`、`node-b` 槽位 0。
- **对照表**　复核 41 行、6 列，覆盖 REQ-001 至 REQ-019，REQ-020 标明已撤销，REQ-021 标明进行中。79 处仓库内链接均可定位，含 19 处锚点。测试位置列共 61 处，核对了 45 处 Go 函数引用（39 个不同声明）、8 处脚本或前端测试和 8 处文档或记录。对照 Makefile 与 CI 工作流，确认 06 的容器冒烟纳入 CI，07 的六场景和碎片演示均为人工。植入缺陷实验、基准报告生成、kind 实测和人工验收单独列证。
- **清理**　两个容器正常停止，退出码均为 0。本次创建的容器、卷、镜像、临时克隆和临时文件已清理，8080 端口已释放，原工作区未新增忽略文件。
