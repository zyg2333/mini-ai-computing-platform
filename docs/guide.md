# 使用指南

[返回 README](../README.md) · [项目需求](requirements.md) · [系统架构](architecture.md) · [目录规划](project-structure.md)

本页汇总本地安装、单端口运行、控制台操作走查、节点拓扑配置、调度策略选择、双终端开发以及数据库重置与日常维护。

## 首次安装

以 Linux 或 WSL2 为例，先准备好 Git、GNU Make 和 Bash。克隆仓库后，在仓库根目录核对工具版本并安装依赖。

- **Go 1.27+**。CI 从 [go.mod](../go.mod) 的 `go` 指令读取具体版本，本地工具链应满足该文件指定的最低补丁版本。首次编译时 Go 会自动下载模块。
- **Node.js 24+** 和 npm。CI 从 [.nvmrc](../.nvmrc) 读取版本。使用 nvm 时，若本机还没有对应版本，先执行 `nvm install`。推荐在每个使用 Node 的终端执行 `nvm use`。已安装匹配版本的 Node 可跳过 nvm。
- 平台使用纯 Go SQLite 驱动，构建和运行无需 C 编译器。Go 竞态测试需要启用 CGO 并安装 C 编译器（如 GCC）。冒烟测试还需要 curl。

首次运行前，按 `web/package-lock.json` 安装前端依赖：

```sh
make deps
```

## 单端口运行与接口速览

```sh
make run
```

这条命令先构建前后端，再由 Go 监听 `:8080`，同时提供页面和 API。看到 `platform started` 后，打开 [http://localhost:8080/](http://localhost:8080/)。首页顶栏应显示“已连接”、Git 版本、`schema v2`，以及“模拟模式 | 可运行优先 | Best Fit”。首次业务迁移会创建平台元信息、节点、槽位、任务和任务事件表。

| 地址 | 模拟模式下的正常结果 |
|---|---|
| [/healthz](http://localhost:8080/healthz) | 数据库可用时返回 HTTP 200 和 `{"status":"ok"}` |
| [/api/system](http://localhost:8080/api/system) | 返回含 `version`、`schemaVersion`、`mode`、`queuePolicy` 和 `placement` 的 JSON |
| [GET /api/tasks](http://localhost:8080/api/tasks) | 按状态筛选、排序和分页，返回当前页、符合条件的总数和全部任务的各状态计数。默认返回最近提交的 20 项 |
| `POST /api/tasks` | 提交 `{"name":"train-v1","requestedGpus":4}`，接受后返回 HTTP 201 和任务视图 |
| `GET /api/tasks/{id}` | 返回任务视图，外加按发生顺序排列的 `events`：提交、放行到哪些槽位、完成或取消时归还了哪些槽位 |
| `POST /api/tasks/{id}/complete` | 完成运行中的任务，返回 `{changed, task}` |
| `POST /api/tasks/{id}/cancel` | 取消排队中或运行中的任务，返回 `{changed, task}` |
| [GET /api/cluster](http://localhost:8080/api/cluster) | 返回各节点的容量、空闲量和槽位归属，以及总容量、全局空闲和单节点最多空闲 |

按 **Ctrl+C** 停止服务。只需构建时运行 `make build`，产物为 `.local/bin/platform` 和 `web/dist/`。

## 操作走查

以下走查默认从空库和默认拓扑（`node-a` 4 个 GPU、`node-b` 2 个 GPU）开始，对应[需求基线 §3](requirements.md#3-六个必测场景) 的核心场景。此时“节点占用”中的 6 个槽位都显示“空闲”，带虚线边框，不能点击。

若要用脚本走查，请在手动提交前按 [README 的演示步骤](../README.md#演示脚本)运行 `make demo`，或用 `--url` 驱动浏览器中打开的空平台。AC-05 会重复完成 A、连续两次取消 C，AC-06 会申请 0 个 GPU，再完成和取消不存在的任务。终态行没有操作按钮，这些请求的返回值可在终端查看，控制台自动刷新后可核对任务状态和槽位归属。

### 提交与排队

提交时，平台先去掉任务名称首尾的空白，再校验长度和允许的字符。在空库和默认拓扑下，依次提交 A（4 个 GPU）、B（2 个）、C（1 个）：

- A 和 B 分别在 `node-a` 和 `node-b` 运行，C 排队并显示“总量不足，全局空闲 0 个”。
- 任务表格第一行是 C，概览显示运行 2、排队 1、全局空闲 0。
- 节点占用中 `node-a` 的 4 个槽位都显示 A 和它的短 ID。槽位归属变化时，外侧会出现一圈深色描边，持续 3 秒。
- 如果提示提交结果未知，请先查看列表，重复提交会创建新任务。

### 完成、取消与重试

- 点击 A 行的“完成”，C 会自动在 `node-a` 槽位 0 运行，全局空闲变为 3。
- 点击 C 行的“取消”并确认后，全局空闲变为 4，B 仍在运行。
- 完成或取消的结果未知时，可点“重试”重发同一操作。任务已处于目标状态时会提示“无变化”，接口返回 HTTP 200 和 `changed=false`。

### 详情抽屉与槽位联动

点击任务行、提交反馈中的“查看”或已占用的槽位，右侧抽屉显示完整 ID、当前位置或排队原因，以及事件时间线。

- 完成 A 之后，A 的时间线仍记录它曾占用并归还了 `node-a` 槽位 0–3；排队中被取消的任务显示“未占用资源”。
- 将鼠标悬停在任务行上，或打开任务详情，该任务占用的槽位就会加深底色，并显示一圈深色内描边。
- 抽屉打开时仍可在表格中完成或取消任务。

下图截于完成 A 之前。打开 A 的详情后，`node-a` 的 4 个槽位一起高亮。这里和 README 首图使用的本地构建未注入 Git 版本，顶栏显示 `dev`。

![任务详情抽屉与节点槽位联动示例](images/task-detail-drawer.png)

### 筛选、排序与分页

任务表格每页显示 20 项。点击状态按钮可筛选，点击“GPU”“等待”或“提交时间”列标题可切换排序。“提交时间”列按提交序号排序，即使提交时间相同也能区分先后。选中“排队”，再点击“提交时间”列标题切换到升序，即可看到实际队列顺序。提交任务后保留当前筛选、排序和页码。

### 自动刷新与刷新失败处理

任务列表、节点占用和打开的详情每 5 秒自动刷新，标签页隐藏时暂停。刷新成功后，各区块标题旁显示最近一次更新的本地时间。

刷新失败时，只有受影响的区块和对应的概览项保留旧数据，文字颜色不变，标题旁标出“已过时”，左侧加一条色条。区块内的“未能更新”提示会注明数据时间。例如，只有节点占用刷新失败时，总容量、全局空闲和单节点最多空闲会标为过时，任务列表和运行、排队数量仍正常更新。点击“重新加载”只查询该区块，不会重复提交、完成或取消任务。

## 本机 Kubernetes 模式

按 [README](../README.md#本机-kubernetes-模式) 构建平台和建立专用 kind 集群。先核对工作节点均 Ready 且可分配量为 4 和 2。在没有其他平台进程和托管对象时，可以运行以下命令，按终端打印的地址打开浏览器。详见[实测命令和离线核对](evidence/k8s-dispatch.md)。待脚本退出后，可单独运行 `scripts/kind/test-restart.sh` 复跑[重启对账和外部删除实测](evidence/k8s-reconcile.md#复跑)。

```bash
export KUBECONFIG="$PWD/.local/k8s-gate.kubeconfig"
scripts/kind/verify.sh
scripts/kind/test-dispatch.sh "$(date +%Y%m%d%H%M%S)"
```

手动走查使用同一个终端的专用配置，另起本机进程。

```bash
.local/bin/platform --mode=k8s --kube-context=kind-mini-ai-gate --namespace=mini-ai-gate \
    --run-seconds=60 --web-dir=web/dist --db=.local/data/kind.db --addr=127.0.0.1:8080
```

- `--kube-context` 必填。命名空间必须已存在，默认值为 `mini-ai-platform`，专用 kind 集群使用 `mini-ai-gate`。平台等待首次同步，30 秒超时会在监听前退出。数据库不能与模拟模式共用。队列策略仍生效，`--nodes`、`--placement` 在此模式下不起作用。
- 打开 [控制台](http://127.0.0.1:8080/)，提交 2 GPU。查看详情中的 Job 名称、UID、Pod 阶段、节点、最近观测时间和事件。API 的 RUNNING 表示已放行，实际执行看 `execution.podPhase`。运行秒数默认 60，集群确认成功后平台归还额度并检查队列。任务详情中可能在结束事件后补入容器启动事件。手动完成按钮禁用，完成接口返回 409。
- 失败路径可在上述复跑中观察。外部 Job 占满 4 GPU 节点后，`deadline-A` 显示“已放行”和“Pod Pending”，此时 `deadline-B` 排队。约 120 秒后 A 因 `DeadlineExceeded` 失败，B 得到额度。脚本会取消 B 并继续测试取消。
- 再提交一项任务，等 Pod Running 后取消。取消接口先返回 202，页面显示“取消中”，额度仍占用。平台确认 Job、Pod 消失且创建请求已返回后，任务变成“已取消”，额度恢复。再次取消返回 200 和 `changed=false`。排队任务可直接取消。
- 走查后先等所有任务结束，再按 **Ctrl+C** 停止平台。成功或失败的 Job 由集群在结束 300 秒后清理，重跑脚本前请等到对象消失。若不再需要本轮专用集群，在相同配置下用 `scripts/kind/clean.sh` 删除它。重建集群后请另选新的数据库路径。
- 如果已记录 UID 的 Job 被外部删除，且任务仍为 RUNNING，平台会按观测到的同一 UID 的终态条件回写结果。若未观测到终态条件，任务保持 RUNNING 并保留额度，可通过取消恢复。任务一旦进入取消中，即使此后观测到 Job 成功或失败，也会继续取消。
- 若平台在创建 Job 后、记录 UID 前中断，重启时同名 Job 已在删除中，平台不会认领它。请先取消任务，再按 README 的[人工恢复](../README.md#人工恢复)步骤移除删除保护。

## 配置模拟节点

默认使用 `--mode=sim` 和 `--nodes=node-a:4,node-b:2`。构建后可以用独立数据库试用其他拓扑，例如让两个节点各提供 2 个 GPU：

```sh
.local/bin/platform --web-dir web/dist --db .local/data/two-by-two.db --nodes=node-a:2,node-b:2
```

`--nodes` 至少指定一个节点，多个 `名称:容量` 用逗号分隔。节点名必须唯一，长度为 1–63，只能包含小写英文字母、数字和连字符，首尾必须是字母或数字。容量为 1–64 的整数，槽位从 0 开始编号。

首次启动在成功监听端口后保存执行模式和拓扑。如果首次启动因端口占用而失败，可以在同一数据库上改用其他拓扑重试。重启时执行模式必须与数据库一致。

重启时用 `--nodes` 指定完整拓扑，节点顺序不影响结果。可以同时扩容和缩容，平台会按新拓扑复查排队任务。例如，默认拓扑改用 `--nodes=node-a:6,node-b:2,node-c:1` 后，`node-a` 新增槽位 4、5，`node-c` 提供槽位 0，单任务上限提高到 6。

缩容只删除编号大于等于新容量的槽位。比如 `node-a` 从 4 缩到 3 时，槽位 3 必须空闲，即使槽位 0 空闲，平台也不会搬动任务。删除节点要求该节点全部空闲，改名相当于删除旧节点并新增新节点。排队任务的申请 GPU 数也不能超过新拓扑中容量最大的节点所能提供的数量。

如果任一条件不满足，平台会在监听端口前拒绝启动，在标准错误中列出数据库路径、各节点的容量变化和全部受影响的任务及原因。数据库保持不变，可改回原拓扑启动，处理报告中的任务后再重试。

## 选择调度策略

- `--queue-policy=runnable-first`（默认）按提交顺序检查任务，跳过暂时放不下的任务。`strict-fifo` 在第一个放不下的任务处停止，后面能放下的任务显示“被队头阻塞”。
- `--placement=best-fit`（默认）选择放置后剩余空闲最少的节点。`first-fit` 按节点名字节序选择第一个放得下的节点。两种策略都优先使用节点内编号最小的空闲槽位。

默认组合的依据来自离线调度基准。在两种拓扑、5 个固定种子上，可运行优先相对严格先来，平均等待、最大等待和全部完成用时都更短。Best Fit 只在 `8+8+4+2` 拓扑的平均等待上稳定优于 First Fit，其余各项无一致差异。实验条件和适用边界见[离线调度基准证据](evidence/scheduling-benchmark.md#策略取舍与适用边界)。

启动摘要和控制台顶栏都会显示当前策略。策略不写入数据库，每次重启都可以重新指定。已有数据库在监听端口前一并提交拓扑变化和本轮调度结果，已放行任务保留原有槽位。即使端口被占用，已提交的拓扑变化和放行也会保留，可在启动日志中查看各节点的容量变化。

## 双终端开发

如果正在运行 `make run`，先按 **Ctrl+C** 释放 8080 端口。两个终端都从仓库根目录启动。

| 终端 | 命令 | 用途 |
|---|---|---|
| 1 | `make dev-api` | 编译并启动 Go 服务，提供 API 和健康检查，版本为 `dev` |
| 2 | `make dev-web` | 启动 Vite，支持前端热更新 |

打开 Vite 打印的地址（通常为 [http://localhost:5173/](http://localhost:5173/)）。Vite 将 `/api` 和 `/healthz` 代理到 `http://localhost:8080`。修改 Go 代码后重启终端 1 的服务。页面在前台时每 5 秒查询一次系统信息，后端不可用时显示“连接失败”，恢复后会自动更新。

## 数据库重置与日常维护

### 重置本地数据库

**重置会删除数据。** 平台首次启动时自动创建 `.local/data/platform.db` 并执行迁移。需要从空库开始时，先停止平台，确认不再需要本地数据，再运行：

```sh
make db-reset
```

它会删除默认数据库及其 `-wal`、`-shm` 文件，下次启动时重建。

### 契约生成与浏览器测试

- 修改 [OpenAPI 契约](../api/openapi.yaml) 后，用 `make gen` 更新并提交 [web/src/api/schema.d.ts](../web/src/api/schema.d.ts)，不要手动编辑生成文件。
- 浏览器测试单独运行，日常 `make check` 无需安装浏览器或额外的系统库。首次运行或升级 Playwright 后，在 `make deps` 之后安装无头 Chromium（在 Linux 或 WSL2 中，安装系统库可能需要 `sudo` 权限）：

```sh
npm --prefix web run e2e:install
make e2e
```

`make e2e` 复用 `make smoke` 的平台二进制和 `web/dist/`，缺少二进制或首页时自动构建。修改前后端源码后先运行 `make smoke` 更新产物。测试用独立的临时数据库和本机临时端口启动默认配置，退出时停止平台并清理临时目录。[主路径](../web/e2e/task-lifecycle.spec.ts)依次提交 A、B、C，核对完成 A 后原先排队的 C 在 `node-a` 槽位 0 运行、全局空闲 3 个，再核对申请 0 个 GPU 时字段下方报错且任务表格不变。

### 维护 Job 映射金标准

有意修改 Job 映射时，用 `go test ./internal/jobmanifest -run '^TestGoldenJobs$' -update` 重新生成 `internal/jobmanifest/testdata/` 中的金标准，逐字段审阅 diff 后随 PR 提交，不要静默覆盖。[独立 Job 金标准](../internal/jobmanifest/testdata/S1.yaml)同时嵌入[Kubernetes 设计说明](k8s-design.md#独立示例)，修改后需同步文档中的代码块，`make check` 会核对两者一致。运行 `make help` 可查看全部命令说明。
