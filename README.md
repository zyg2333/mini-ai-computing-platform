# Mini AI Computing Platform

轻量级 GPU 任务管理与调度平台。目前支持配置模拟节点拓扑，重启时可以扩容，也可以在不影响现有任务时缩容。可以通过 `/healthz` 确认数据库是否可用，在首页控制台查看后端连接状态、版本、执行模式和调度策略，提交、完成或取消任务，查看放行位置或排队原因。本地运行和测试无需 GPU 或 Kubernetes 集群。

Go 单进程提供 HTTP 接口，用 SQLite 在本地持久化数据，省去单独部署数据库的步骤。React 控制台使用 Ant Design 组件，通过 TanStack Query 查询系统信息、任务列表、任务详情和节点占用。前端 TypeScript 类型从 [OpenAPI 契约](api/openapi.yaml) 生成，Go 测试用同一份契约校验实际响应。

## 首次安装

以 Linux 或 WSL 为例，先准备好 Git、GNU Make 和 Bash。克隆仓库后，在仓库根目录核对工具版本并安装依赖。

- **Go 1.27+**。CI 从 [go.mod](go.mod) 的 `go` 指令读取具体版本，本地工具链应满足该文件指定的最低补丁版本。首次编译时 Go 会自动下载模块。
- **Node.js 24+** 和 npm。CI 从 [.nvmrc](.nvmrc) 读取版本。使用 nvm 时，若本机还没有对应版本，先执行 `nvm install`。推荐在每个使用 Node 的终端执行 `nvm use`。已安装匹配版本的 Node 可跳过 nvm。
- 平台使用纯 Go SQLite 驱动，构建和运行无需 C 编译器。Go 竞态测试需要启用 CGO 并安装 C 编译器（如 GCC）。冒烟测试还需要 curl。

首次运行前，按 `web/package-lock.json` 安装前端依赖。

```sh
make deps
```

## 单端口运行

```sh
make run
```

这条命令先构建前后端，再由 Go 监听 `:8080`，同时提供页面和 API。看到 `platform started` 后，打开 [http://localhost:8080/](http://localhost:8080/)。首页顶栏应显示“已连接”、Git 版本、`schema v1`，以及“模拟模式 | 可运行优先 | Best Fit”。首次业务迁移会创建平台元信息、节点、槽位、任务和任务事件表。

| 地址 | 正常结果 |
|---|---|
| [/healthz](http://localhost:8080/healthz) | 数据库可用时返回 HTTP 200 和 `{"status":"ok"}` |
| [/api/system](http://localhost:8080/api/system) | 返回含 `version`、`schemaVersion`、`mode`、`queuePolicy` 和 `placement` 的 JSON |
| [GET /api/tasks](http://localhost:8080/api/tasks) | 按状态筛选、排序和分页，返回当前页、符合条件的总数和全部任务的各状态计数。默认返回最近提交的 20 项 |
| `POST /api/tasks` | 提交 `{"name":"train-v1","requestedGpus":4}`，接受后返回 HTTP 201 和任务视图 |
| `GET /api/tasks/{id}` | 返回任务视图，外加按发生顺序排列的 `events`：提交、放行到哪些槽位、完成或取消时归还了哪些槽位 |
| `POST /api/tasks/{id}/complete` | 完成运行中的任务，返回 `{changed, task}` |
| `POST /api/tasks/{id}/cancel` | 取消排队中或运行中的任务，返回 `{changed, task}` |
| [GET /api/cluster](http://localhost:8080/api/cluster) | 返回各节点的容量、空闲量和槽位归属，以及总容量、全局空闲和单节点最多空闲 |

提交时，平台先去掉任务名称首尾的空白，再校验长度和允许的字符。在空库和默认拓扑下，依次提交 A（4 个 GPU）、B（2 个）、C（1 个）。A 和 B 分别在 node-a 和 node-b 运行，C 排队并显示“总量不足，全局空闲 0 个”。任务表格第一行是 C，概览显示运行 2、排队 1、全局空闲 0。节点占用中 node-a 的 4 个槽位都显示 A，刚拿到槽位时会描边高亮 3 秒。如果提示提交结果未知，请先查看列表，重复提交会创建新任务。

点击 A 行的“完成”，C 会自动在 node-a 槽位 0 运行，全局空闲变为 3。点击 C 行的“取消”并确认后，全局空闲变为 4，B 仍在运行。完成或取消的结果未知时，可点“重试”重发同一操作。任务已处于目标状态时会提示“无变化”，接口返回 HTTP 200 和 `changed=false`。

点击任务行、提交反馈中的“查看”或已占用的槽位，右侧抽屉显示完整 ID、当前位置或排队原因，以及事件时间线。完成 A 之后，A 的时间线仍记录它曾占用并归还了 node-a 槽位 0–3；排队中被取消的任务显示“未占用资源”。抽屉打开时仍可在表格中完成或取消任务，鼠标悬停的任务和打开的任务所占的槽位会加深底色。

任务表格每页显示 20 项。点击状态按钮可筛选，点击“GPU”“等待”或“提交时间”列标题可切换排序。“提交时间”列按提交序号排序，即使提交时间相同也能区分先后。选中“排队”，再点击“提交时间”列标题切换到升序，即可看到实际队列顺序。提交任务后保留当前筛选、排序和页码。

任务列表、节点占用和打开的详情每 5 秒自动刷新，标签页隐藏时暂停。各区块标题旁显示最近一次更新的本地时间。刷新失败时，页面调暗该区块的旧数据和对应的概览数字。点击“重新加载”只查询该区块，不会重复提交、完成或取消任务。

按 **Ctrl+C** 停止服务。只需构建时运行 `make build`，产物为 `.local/bin/platform` 和 `web/dist/`。

## 配置模拟节点

默认使用 `--mode=sim` 和 `--nodes=node-a:4,node-b:2`。构建后可以用独立数据库试用其他拓扑，例如让两个节点各提供 2 个 GPU。

```sh
.local/bin/platform --web-dir web/dist --db .local/data/two-by-two.db --nodes=node-a:2,node-b:2
```

`--nodes` 至少指定一个节点，多个 `名称:容量` 用逗号分隔。节点名必须唯一，长度为 1–63，只能包含小写英文字母、数字和连字符，首尾必须是字母或数字。容量为 1–64 的整数，槽位从 0 开始编号。

首次启动在成功监听端口后保存执行模式和拓扑。如果首次启动因端口占用而失败，可以在同一数据库上改用其他拓扑重试。重启时执行模式必须与数据库一致。`--mode=k8s` 尚未实现，平台会拒绝启动。

重启时用 `--nodes` 指定完整拓扑，节点顺序不影响结果。可以同时扩容和缩容，平台会按新拓扑复查排队任务。例如，默认拓扑改用 `--nodes=node-a:6,node-b:2,node-c:1` 后，node-a 新增槽位 4、5，node-c 提供槽位 0，单任务上限提高到 6。

缩容只删除编号大于等于新容量的槽位。比如 node-a 从 4 缩到 3 时，槽位 3 必须空闲，即使槽位 0 空闲，平台也不会搬动任务。删除节点要求该节点全部空闲，改名相当于删除旧节点并新增新节点。排队任务的申请 GPU 数也不能超过新拓扑中容量最大的节点所能提供的数量。

如果任一条件不满足，平台会在监听端口前拒绝启动，在标准错误中列出数据库路径、各节点的容量变化和全部受影响的任务及原因。数据库保持不变，可改回原拓扑启动，处理报告中的任务后再重试。

## 选择调度策略

- `--queue-policy=runnable-first`（默认）按提交顺序检查任务，跳过暂时放不下的任务。`strict-fifo` 在第一个放不下的任务处停止，后面能放下的任务显示“被队头阻塞”。
- `--placement=best-fit`（默认）选择放置后剩余空闲最少的节点。`first-fit` 按节点名字节序选择第一个放得下的节点。两种策略都优先使用节点内编号最小的空闲槽位。

默认组合的依据来自离线调度基准。在两种拓扑、5 个固定种子上，可运行优先相对严格先来，平均等待、最大等待和全部完成用时都更短。Best Fit 只在 8+8+4+2 拓扑的平均等待上稳定优于 First Fit，其余各项无一致差异。实验条件和适用边界见[离线调度基准证据](docs/evidence/scheduling-benchmark.md#策略取舍与适用边界)。

启动摘要和控制台顶栏都会显示当前策略。策略不写入数据库，每次重启都可以重新指定。已有数据库在监听端口前一并提交拓扑变化和本轮调度结果，已放行任务保留原有槽位。即使端口被占用，已提交的拓扑变化和放行也会保留，可在启动日志中查看各节点的容量变化。

## 双终端开发

如果正在运行 `make run`，先按 **Ctrl+C** 释放 8080 端口。两个终端都从仓库根目录启动。

| 终端 | 命令 | 用途 |
|---|---|---|
| 1 | `make dev-api` | 编译并启动 Go 服务，提供 API 和健康检查，版本为 `dev` |
| 2 | `make dev-web` | 启动 Vite，支持前端热更新 |

打开 Vite 打印的地址（通常为 [http://localhost:5173/](http://localhost:5173/)）。Vite 将 `/api` 和 `/healthz` 代理到 `http://localhost:8080`。修改 Go 代码后重启终端 1 的服务。页面在前台时每 5 秒查询一次系统信息，后端不可用时显示“连接失败”，恢复后会自动更新。

## 测试与维护

| 命令 | 用途 |
|---|---|
| `make test` | 运行 Go 竞态测试、前端 Vitest 测试、植入实验判定测试、Job 实验的离线判据测试和 E2E 启动脚本的中断测试，无需浏览器或集群 |
| `make check` | 检查代码、格式和类型，运行上述测试，重新生成前端类型并检查差异 |
| `make bench-sched` | 在内存中重放人工算例和两种拓扑下的随机负载，向标准输出打印 Markdown 调度基准报告 |
| `node scripts/task-reliability.mjs` | 在临时工作树中复跑 REQ-019 的四种植入缺陷，约需 9 分钟，需要 Git 和支持竞态检查的 CGO 环境，见[任务可靠性验证证据](docs/evidence/task-reliability.md) |
| `scripts/kind/test-design.sh <运行编号>` | 在已建好的门禁 kind 集群上复跑 Job 截止时间、终止宽限和删除保护三项实验，约需 9 分钟，见[06 kind 实测](docs/evidence/k8s-design.md#环境与复跑) |
| `make smoke` | 构建并用临时数据库和临时端口验证首页、健康检查、系统信息及 SIGTERM 正常退出 |
| `make e2e` | 用 Playwright 驱动 Chromium 在真实平台上验证 AC-01 至 AC-04 和申请 0 个 GPU 的错误提示 |
| `make help` | 列出全部命令和说明 |

[CI](.github/workflows/ci.yml) 在 PR 和推送到 `main` 时依次运行 `make deps`、`make check`、`make smoke`，然后安装无头 Chromium 并运行 `make e2e`。修改契约后用 `make gen` 更新并提交 `web/src/api/schema.d.ts`，不要手动编辑生成文件。

有意修改 Job 映射时，用 `go test ./internal/jobmanifest -run '^TestGoldenJobs$' -update` 重新生成 `internal/jobmanifest/testdata/` 中的金标准，逐字段审阅 diff 后随 PR 提交，不要静默覆盖。S1 同时嵌入[设计说明](docs/k8s-design.md#独立示例)，修改后同步文档中的代码块，`make check` 会核对两者。

浏览器测试单独运行，日常 `make check` 无需安装浏览器或额外的系统库。首次运行或升级 Playwright 后，在 `make deps` 之后安装无头 Chromium。在 Linux 或 WSL 中，安装系统库可能需要 sudo 权限。

```sh
npm --prefix web run e2e:install
make e2e
```

`make e2e` 复用 `make smoke` 的平台二进制和 `web/dist/`，缺少二进制或首页时自动构建。修改前后端源码后先运行 `make smoke` 更新产物。测试用独立的临时数据库和本机临时端口启动默认配置，退出时停止平台并清理临时目录。[主路径](web/e2e/task-lifecycle.spec.ts) 依次提交 A、B、C，核对完成 A 后原先排队的 C 在 node-a 槽位 0 运行、全局空闲 3 个，再核对申请 0 个 GPU 时字段下方报错且任务表格不变。

**重置会删除数据。** 平台首次启动时自动创建 `.local/data/platform.db` 并执行迁移。需要从空库开始时，先停止平台，确认不再需要本地数据，再运行 `make db-reset`。它会删除默认数据库及其 `-wal`、`-shm` 文件，下次启动时重建。

## 已知限制与后续工作

- Kubernetes 技术门禁已于 2026-12-17 完成，选定路线 K，证据见 [门禁证据](docs/evidence/k8s-gate.md)。平台尚未接入集群执行。使用门禁原型 `cmd/k8s-gate` 和 `scripts/kind/` 做实测时需单独准备 kind 集群。默认测试只离线核对实验判据。
- 静态资源的打包方式尚未确定，容器构建留到交付阶段。目前需要本地工具链构建，运行时要保留 `web/dist/`。
- 可靠性验证未覆盖进程强杀、断电和并发提交，也未覆盖 HTTP 层和页面层的并发。轮询与写入并发时的读延迟留到基线发布阶段测量。详见[任务可靠性验证证据](docs/evidence/task-reliability.md#未验证项)。
- 离线调度基准使用固定负载参数和 5 个种子，节点保护仅供离线比较。复现方式和验证范围见[离线调度基准证据](docs/evidence/scheduling-benchmark.md)。
- [Kubernetes 设计说明](docs/k8s-design.md)已回答 REQ-008 的五个问题，并附一份独立 Job YAML。[06 kind 实测（011、013、017）](docs/evidence/k8s-design.md)确认该示例能运行，截止时间计入 Pending，删除时 5 秒终止宽限生效。[06 kind 实测（019、022、024）](docs/evidence/k8s-design.md)确认托管 Job 的 TTL 到期后，Pod 先消失，Job 保留至脚本移除 `result-sync`。平台结果回写待 08K 验证。

更多背景见[需求与验收标准](docs/requirements.md)、[系统架构](docs/architecture.md)和[目录规划](docs/project-structure.md)。
