# Mini AI Computing Platform

轻量级 GPU 任务管理与调度平台，采用 Go 模块化单体、SQLite 本地持久化与 React 控制台，可在普通开发机上无需真实 GPU 或 Kubernetes 集群复现任务提交、单节点 GPU 槽位分配、排队恢复、并发终态一致性与离线调度基准。另提供可选的 Kubernetes 执行模式，在本机 kind 集群上按额度放行任务、派发 Job，并回写结果和处理取消。[kind 重启实测](docs/evidence/k8s-reconcile.md)验证了数据库状态注入后的同名认领、停机期间成功结束的任务在重启后的结果回写和额度归还，以及 Job 被外部删除后保留额度、用户取消后只归还一次。

![Mini AI Computing Platform 主界面：默认拓扑下 A、B 运行中，C 因总量不足排队](docs/images/console-overview.png)

截图来自未注入版本号的本地构建，顶栏显示 `dev`。

## 交付完成度

下表按原题交付要求逐项列出当前状态与核对入口。尚未交付的材料如实标出当前状态，不使用占位链接。

| 原题要求 | 状态 | 入口 | REQ 编号 |
|---|---|---|---|
| Git 仓库与开发记录 | 已完成 | [仓库主页](https://github.com/zyg2333/mini-ai-computing-platform) · [主干提交历史](https://github.com/zyg2333/mini-ai-computing-platform/commits/main) | REQ-009 |
| 功能分支与提交 | 已完成 | [已合并 PR 与功能分支](https://github.com/zyg2333/mini-ai-computing-platform/pulls?q=is%3Apr+is%3Amerged) | REQ-009 |
| PR 展示核心改动与验证 | 已完成 | [PR #3（核心调度、任务生命周期与控制台）](https://github.com/zyg2333/mini-ai-computing-platform/pull/3) · [PR #5（并发一致性与拓扑恢复）](https://github.com/zyg2333/mini-ai-computing-platform/pull/5) · [PR #6（离线调度基准）](https://github.com/zyg2333/mini-ai-computing-platform/pull/6) · [PR #7（Kubernetes 设计与 Job 映射）](https://github.com/zyg2333/mini-ai-computing-platform/pull/7) · [PR #11（Kubernetes 执行模式的派发、回写与取消）](https://github.com/zyg2333/mini-ai-computing-platform/pull/11) · [PR #12（Kubernetes 执行模式的重启对账）](https://github.com/zyg2333/mini-ai-computing-platform/pull/12) | REQ-009 |
| README | 已完成 | 本文档（[快速开始](#快速开始) · [架构](#架构) · [领域模型与状态机](#领域模型与状态机) · [核心逻辑导读](#核心逻辑导读) · [技术选型](#技术选型) · [测试方法](#测试方法) · [已知限制](#已知限制与未完成项)） | REQ-010 |
| 普通开发环境复现 | 已完成 | [Docker 路径](#docker-路径) · [本地工具链](#本地工具链) · [演示脚本](#演示脚本) · [使用指南](docs/guide.md) | REQ-010、REQ-017 |
| 可运行的系统 | 已完成 | [本地工具链](#本地工具链) · [操作走查](docs/guide.md#操作走查) | REQ-001–REQ-006、REQ-010、REQ-012–REQ-016 |
| 自动化测试 | 已完成 | [验证对照表](docs/verification.md) · [测试方法](#测试方法) · [CI 工作流](.github/workflows/ci.yml) · [任务可靠性验证证据](docs/evidence/task-reliability.md) · [离线调度基准证据](docs/evidence/scheduling-benchmark.md) | REQ-007、REQ-018、REQ-019 |
| Kubernetes 设计说明 | 已完成 | [Kubernetes 设计说明摘要与分工图](docs/k8s-design.md#摘要) · [独立 Job YAML](docs/k8s-design.md#独立示例) | REQ-008 |
| AI 使用说明 | 已完成 | [AI 使用说明](docs/ai-usage.md) | REQ-011 |
| 选定的深入方向（Kubernetes 执行模式） | 已完成，有已知限制 | [ADR-0001](docs/adr/0001-kubernetes-execution-mode.md) · [Kubernetes 可行性验证证据](docs/evidence/k8s-gate.md) · [Job 集群实验证据](docs/evidence/k8s-design.md) · [平台 kind 实测](docs/evidence/k8s-dispatch.md) · [重启实测与客户端测试](docs/evidence/k8s-reconcile.md) · [限制与人工恢复](#kubernetes-执行模式的限制) | REQ-021 |

## 快速开始

### Docker 路径

Docker 路径仅支持模拟模式。准备好能运行 Linux 容器的 Docker，在仓库根目录执行以下两条命令。构建使用当前目录的源码，`VERSION` 只设置平台报告的版本号（本例为 `v1.0.0`）。

```sh
docker build --build-arg VERSION=v1.0.0 -t mini-ai-computing-platform .
docker run -d --name mini-ai -p 127.0.0.1:8080:8080 -v mini-ai-data:/data mini-ai-computing-platform
```

打开 [http://localhost:8080/](http://localhost:8080/)，顶栏应显示“已连接”和“版本 v1.0.0”。默认使用模拟模式、可运行优先和 Best Fit，两个节点共 6 个 GPU 槽位。要自定义拓扑，可在镜像名后追加 `--nodes node-a:8,node-b:4`。

- 要**保留任务并重建容器**，依次执行 `docker stop mini-ai` 和 `docker rm mini-ai`，再执行上面同一条 `docker run`。数据库保存在命名卷 `mini-ai-data` 中，重新打开首页仍可看到原来的任务。
- 要**重置数据**，停止并删除容器后执行 `docker volume rm mini-ai-data`。这会永久删除该卷中的所有数据。再次运行容器会自动创建空卷。
- 运行自动化测试、静态检查和基准仍需[本地工具链](#本地工具链)。
- 省略 `--build-arg VERSION=...` 时版本为 `dev`。开发者可在 Git 工作区执行 `make image` 构建同名镜像，版本自动取自 `git describe --tags --always --dirty`。

### 本地工具链

需准备 Git、GNU Make、Bash、**Go 1.27+**（见 [go.mod](go.mod)）和 **Node.js 24+**（见 [.nvmrc](.nvmrc)）。平台采用纯 Go SQLite 驱动，构建和运行无需 C 编译器。在仓库根目录执行：

```sh
make deps
make run
```

看到 `platform started` 后打开 [http://localhost:8080/](http://localhost:8080/)。成功时应看到：

- 首页顶栏显示“已连接”、Git 版本、`schema v2` 以及“模拟模式 | 可运行优先 | Best Fit”。
- 概览区显示总容量 6、全局空闲 6、单节点最多空闲 4；节点占用区显示默认拓扑 `node-a`（4 GPU）和 `node-b`（2 GPU），全部槽位空闲。
- 提交表单可直接提交任务并观察状态、槽位归属和排队原因。按 **Ctrl+C** 停止服务。

完整的控制台操作走查、HTTP 接口速览、自定义节点拓扑、调度策略切换、双终端开发和数据库重置，见[使用指南](docs/guide.md)。

### 本机 Kubernetes 模式

模拟模式仍是默认值。要把任务交给 kind 执行，请在本机另备 Docker、kind 和 kubectl。Docker 本地需要 `kindest/node:v1.37.0` 和 `busybox:latest`，后者必须匹配[Kubernetes 可行性验证使用的镜像摘要](docs/evidence/k8s-gate.md#镜像导入)。在仓库根目录的同一个 Bash 中执行以下命令。首次建群前用 `kind get clusters` 确认没有同名集群。若已有专用集群和配置，设置 `KUBECONFIG` 后跳到 `verify.sh`。

```bash
make deps
make build
export KUBECONFIG="$PWD/.local/k8s-gate.kubeconfig"
kubectl config set current-context kind-mini-ai-gate
scripts/kind/up.sh
scripts/kind/setup-gpu.sh
scripts/kind/verify.sh
```

先用 `scripts/kind/test-dispatch.sh "$(date +%Y%m%d%H%M%S)"` [复跑派发、回写与取消](docs/evidence/k8s-dispatch.md)。脚本打印临时网址，打开它可以看到任务运行、完成、因等待超时失败和取消。脚本要求命名空间内没有平台托管对象，运行约 6 分钟。待脚本退出后，可单独[复跑重启对账](docs/evidence/k8s-reconcile.md#复跑)。手动试用时单独启动平台，使用独立的 K 模式数据库。

```bash
.local/bin/platform --mode=k8s --kube-context=kind-mini-ai-gate --namespace=mini-ai-gate \
    --run-seconds=60 --web-dir=web/dist --db=.local/data/kind.db --addr=127.0.0.1:8080
```

打开 [控制台](http://127.0.0.1:8080/)，提交 2 GPU 任务。“已放行”表示取得额度，“Pod Running”表示容器已启动。等待自动完成，或在运行时点“取消”，观察额度变化。集群负责报告结果，不能手动完成。更多[操作、失败复现与清理步骤](docs/guide.md#本机-kubernetes-模式)。

![kind 实测中，success 已放行 2 个 GPU，执行进展为 Pod Running，剩余额度 4](docs/images/kubernetes-running.png)

截图来自提交 [`bdfc503`](https://github.com/zyg2333/mini-ai-computing-platform/commit/bdfc5032608097e9fc487c0493289bfd58644e0d) 的[派发实测](docs/evidence/final-delivery.md#派发回写与取消)。脚本编译平台时未注入版本号，所以顶栏显示 `dev`。两个工作节点登记的都是模拟 GPU。

### 支持的环境

- **Linux / WSL2**：已验证，支持全部构建、运行与自动化测试。本次复现只在单台 Linux/WSL2 机器的新克隆中完成，见[交付前的复现记录](docs/evidence/final-delivery.md)。
- **macOS**：未验证。
- **Windows**：原生环境未验证，请使用 WSL2 或 [Docker 路径](#docker-路径)。

## 架构

```mermaid
flowchart LR
    Browser["浏览器"] --> Console["React 控制台"]
    Console --> API["HTTP API（httpapi）"]
    API --> Service["服务与调度器（service / scheduler）"]
    Service --> SQLite["SQLite（store）"]
    Service -. "可选：Kubernetes 执行模式" .-> K8s["Kubernetes 集群"]
```

- **模块化单体**：单仓库、根目录单 Go 模块、单进程同端口同时提供 HTTP API 和前端静态资源（`cmd/platform` 组装依赖），便于本地单实例演示与部署。
- **调度器纯计算**：`scheduler` 只读取显式传入的领域快照、策略、当前时刻与预留，直接或间接不依赖 SQL、HTTP 或 Kubernetes 客户端；在线模拟与离线调度基准（`bench`）共用同一套纯调度器。
- **单写事务**：`service` 持有进程内写锁并划定事务范围，在同一写事务内协调 `scheduler` 重调度与 `store` 事务读写；`store` 通过单连接 SQLite（WAL、外键约束、`synchronous=FULL`、`BEGIN IMMEDIATE`）持久化终态更新、槽位归还、放行结果与事件历史，保障不变量一致。
- **接口与扩展边界**：`httpapi` 将请求映射为服务操作、转换 HTTP 响应并单独处理静态资源，真实路由响应在契约测试中按 [OpenAPI 契约](api/openapi.yaml) 校验；`jobmanifest` 提供纯函数的离线 Job 映射，供设计示例与集群派发共用；集群访问模块 `k8s` 通过入口注入的同步接口与 `service` 协作，不直接读写平台数据库。

完整决策状态、模块依赖与一致性规则见[系统架构](docs/architecture.md)（[§1 决策状态](docs/architecture.md#1-决策状态) · [§2 后端模块与依赖](docs/architecture.md#2-后端模块与依赖)）与[目录规划](docs/project-structure.md)。

## 领域模型与状态机

两种执行模式共用同一套任务生命周期，资源记账的口径不同：模拟模式按**槽位**记账，Kubernetes 模式（下称 K 模式）只记**额度**。一份平台数据只属于一种执行模式。术语见[领域词表](GLOSSARY.md)。

### 两种模式的对照

| 维度 | 模拟模式 | Kubernetes 模式 |
|---|---|---|
| 节点 | 启动参数 `--nodes` 给出的名称和 GPU 容量，运行中不变 | 集群中带 `mini-ai-platform.io/gpu-node=true` 标签的 Node。合格条件为 Ready 且可分配 GPU 大于 0 |
| 资源记账 | 按槽位编号记录归属，每个槽位同一时刻最多属于一项任务 | 只记额度总账：RUNNING 与取消中任务的申请 GPU 数之和，不掌握各节点的空闲量 |
| 任务字段 | 名称、申请 GPU 数、提交序号 | 同左。运行秒数是全局启动参数 `--run-seconds`，不是任务的属性 |
| 放行依据 | 某个节点有足够的空闲槽位，按放置策略（默认 Best Fit）选择节点 | 剩余额度和最大单节点可分配量都满足申请，由 kube-scheduler 选择节点 |
| 排队原因 | 总量不足、资源碎片、被队头阻塞 | 总量不足、被队头阻塞，没有资源碎片 |
| 结束方式 | 用户手动完成或取消 | 集群报告完成或失败。用户取消排队任务立即结束，取消已放行的任务先进入取消中 |

两种模式下，队列都按提交序号排序，队列规则（可运行优先或严格先来）决定能否越过放不下的队头。

### 状态机

下面两张图只画事务提交后对外可观察的转换，每条边都对应领域状态表（[`domain:states`](internal/domain/task.go#L42)）允许的转换。提交时，服务先写入 QUEUED，再在同一事务内调度，所以调用方可能直接看到 RUNNING。是否在本轮放行由资源和队列规则共同决定：严格先来下，放得下的任务也可能因被队头阻塞而排队。之后每当任务进入终态、平台启动，或 K 模式观测到合格节点的可分配总量或最大单节点可分配量发生变化，平台都在同一事务内重新调度排队任务，即图中的“平台调度”。边上标注触发者和资源变化，加粗的是终态。

**模拟模式**

```mermaid
stateDiagram-v2
    direction LR
    [*] --> QUEUED: 用户提交，本轮未获放行
    [*] --> RUNNING: 用户提交，本轮即获放行（占用槽位）
    QUEUED --> RUNNING: 平台调度（占用槽位）
    QUEUED --> CANCELED: 用户取消
    RUNNING --> COMPLETED: 用户完成（归还槽位）
    RUNNING --> CANCELED: 用户取消（归还槽位）
    classDef terminal font-weight:bold,stroke-width:3px
    class COMPLETED, CANCELED terminal
```

**Kubernetes 模式**

```mermaid
stateDiagram-v2
    direction LR
    [*] --> QUEUED: 用户提交，本轮未获放行
    [*] --> RUNNING: 用户提交，本轮即获放行（占用额度）
    QUEUED --> RUNNING: 平台调度（占用额度）
    QUEUED --> CANCELED: 用户取消
    RUNNING --> COMPLETED: 集群观测到 Job Complete=True（归还额度）
    RUNNING --> FAILED: 集群观测到 Job Failed=True（归还额度）
    RUNNING --> CANCELING: 用户取消（仍占额度）
    CANCELING --> CANCELED: 集群观测，直接列举确认 Job 与 Pod 均已消失（归还额度）
    note right of CANCELING
        进入取消中后，观测到的执行结果不改变结局。
    end note
    note left of RUNNING
        已记录 UID 的 Job 被外部删除（已消失或正在删除）且没有终态条件时，
        任务停在 RUNNING 并保留额度，靠取消恢复。
        同 UID 的 Job 已带终态条件时仍按结果正常回写。
    end note
    classDef terminal font-weight:bold,stroke-width:3px
    class COMPLETED, FAILED, CANCELED terminal
```

K 模式没有 `RUNNING → CANCELED` 的直接转换：取消已放行的任务要等平台清理托管 Job，并直接列举确认 Job 与 Pod 都已消失后才归还额度，见[人工恢复](#人工恢复)和[Kubernetes 执行模式的限制](#kubernetes-执行模式的限制)中的“取消与完成竞争”。K 模式的控制台把 RUNNING 显示为“已放行”，因为平台只确认额度已放行，Pod 是否真正在运行要看任务详情中最近一次观测到的 Pod 阶段。

重复操作和 K 模式取消的 HTTP 结果如下，以 [OpenAPI 契约](api/openapi.yaml)为准。成功的响应都带 `changed` 字段，表示本次操作是否改变了任务状态。

| 操作 | HTTP | `changed` |
|---|---|---|
| 两种模式取消排队任务、模拟模式取消运行中任务 | 200 | true |
| 模拟模式完成运行中任务 | 200 | true |
| 模拟模式重复完成或取消，任务已处于相同终态 | 200 | false |
| K 模式首次取消 RUNNING 任务 | 202，状态为 CANCELING，清理完成前仍占额度 | true |
| K 模式重复取消 CANCELING 任务 | 202 | false |
| K 模式重复取消 CANCELED 任务 | 200 | false |
| K 模式对任何已存在的任务请求完成 | 409 `COMPLETE_NOT_SUPPORTED` | — |
| 取消已完成或失败的任务；模拟模式完成排队或已取消的任务 | 409 `STATE_CONFLICT` | — |

### 简化与不足

下表列出本期有意做的简化。已在[已知限制](#已知限制与未完成项)中展开的条目只给出引用。

| 简化 | 影响 | 本期为何可接受 | 扩展方向 |
|---|---|---|---|
| 节点只有名称和 GPU 数 | 没有 CPU、内存或 GPU 型号。模拟模式的节点没有健康状态，K 模式只看 Ready 条件。模拟模式运行中不能增删节点，只能重启时修改拓扑，删除节点要求该节点全部空闲（见[使用指南](docs/guide.md#配置模拟节点)） | 原题只按 GPU 数分配资源，需求基线把运行中增删节点列为范围外 | GPU 型号与节点约束；模拟模式下摘除节点：先停止向该节点放行，已占槽位全部归还后再移除 |
| K 模式假设节点专供平台使用 | 不考虑 cordon 和其他工作负载的占用，平台的剩余额度可能高于集群实际可调度的空闲 GPU 数，见[Kubernetes 执行模式的限制](#kubernetes-执行模式的限制)中的“容量与排队”和“节点被 cordon” | 本机 kind 专用集群上没有其他 GPU 工作负载。kube-scheduler 按真实可分配量调度，不会物理超分 | 观测节点的不可调度标记和已有 Pod 的 GPU 请求，从可分配量中扣除 |
| GPU 同质 | 不区分 GPU 型号，申请只写数量 | 原题只给出 GPU 数量 | GPU 型号：节点记录型号，任务按型号申请，调度时按型号过滤，K 模式映射为节点选择条件 |
| K 模式只记额度总账 | 没有资源碎片这一排队原因。集群因碎片放不下时 Pod 会 Pending，Pending 期间任务仍占用额度。若持续 Pending 到截止时间，平台确认 Job 失败并回写终态后归还额度，见[Kubernetes 执行模式的限制](#kubernetes-执行模式的限制)中的“节点被 cordon” | 节点选择交给 kube-scheduler，平台不重复实现放置。截止时间为持续 Pending 提供兜底 | 观测各节点已用 GPU，放行时按单节点空闲量判断 |
| 任务字段极简 | 没有提交者、优先级、镜像、命令或运行时长。K 模式用 `sleep` 代替工作负载，运行秒数全局统一。执行轮次恒为 1，不重试，见[Kubernetes 执行模式的限制](#kubernetes-执行模式的限制)中的“执行轮次与重派”。模拟模式的任务需要手动完成 | 原题只要求名称和 GPU 数，这些字段不影响调度与一致性的验证 | 按提交者限额：任务记录提交者，放行时再检查该提交者的已放行总量；优先级见下一行 |
| 没有优先级与抢占，可能饥饿 | 默认的可运行优先可能让大任务饥饿。离线基准在 4+2 拓扑、负载强度 ρ=0.8 时，大任务最长等待：严格先来 241.412 秒，可运行优先 201.075 秒，节点保护 133.608 秒。节点保护只在离线基准中比较，在线不启用的原因见[其他限制](#其他限制)中的“饥饿” | 原题不要求优先级。离线基准固定 Best Fit 的随机负载中（两种拓扑、5 个种子），可运行优先的三项指标都优于严格先来 | 防饥饿：按等待时长老化，或在线启用节点保护；优先级与抢占 |
| 单实例 | 当前只支持单实例，平台不检测也不阻止第二个实例。多副本共享数据库时，进程内写锁无法协调不同实例，集群观测、派发、取消和重启对账缺少跨实例的所有权协调。各副本使用独立数据库时，更无法共享资源归属。多副本下的正确性未经验证。SQLite 的立即写事务和占用槽位时的条件更新仍提供一层保护 | 原题不要求高可用，[需求基线 §6](docs/requirements.md#6-范围外与交付方式) 已把多副本协调列为范围外 | 多副本（只写设计，不实现）：用租约选出唯一的调度者；写入时带隔离令牌，拒绝过期调度者的提交；存储改为支持条件写入的共享数据库 |
| 控制台只有浅色主题 | 配色只在浅色主题下按 WCAG 2.2 AA 的文字对比度、非文字对比度和不只靠颜色三条准则核对 | 原题不要求主题切换 | 暗色模式：按同样的三条准则另做一套配色并核对对比度 |
| 以单镜像交付，不分发单个可执行文件 | 二进制不嵌入前端页面，本地运行需要先构建前端 | [Docker 路径](#docker-路径)两条命令即可构建运行，本地工具链的 `make run` 先构建前后端再启动 | 单文件分发：用 `go:embed` 嵌入静态资源，分发单个可执行文件 |
| 只在 Linux/WSL2 上验证 | macOS 与原生 Windows 未实测，见[其他限制](#其他限制)中的“运行平台覆盖范围” | 开发与 CI 环境都是 Linux，Windows 可用 WSL2 或 Docker 路径 | macOS 验证：在 macOS 上运行复现清单 |

## 核心逻辑导读

入口按 `模块:函数` 标注。点击入口或测试可直达源码，复跑命令和覆盖范围见[验证对照表](docs/verification.md)。

| 问题 | 入口 | 关键规则 | 证明它的测试 |
|---|---|---|---|
| 模拟调度 | [`scheduler:Schedule`](internal/scheduler/scheduler.go#L25) | 按提交序号在快照上做纯计算。默认采用可运行优先，跳过放不下的任务。默认的 Best Fit 选放置后剩余槽位最少的节点，平局按节点名字节序选最小者，再取编号最小的空闲槽位 | [可运行优先](internal/service/admission_test.go#L263) · [Best Fit 与平局](internal/service/admission_test.go#L227) |
| K 模式放行 | [`scheduler:ScheduleQuota`](internal/scheduler/quota.go#L12) | 沿用队列规则，申请量须同时满足剩余额度和最大单节点可分配量。平台只记额度，由 kube-scheduler 选节点 | [额度与单节点上限](internal/scheduler/quota_test.go#L11) · [放行响应无槽位](internal/httpapi/quota_test.go#L13) |
| 排队原因 | [`service:loadPlacementsAndQueueReasons`](internal/service/query.go#L197) | 查询时在同一读事务中读取任务和资源占用，按当前队列规则推导排队原因，不另行保存。K 模式还使用内存中与已提交调度结果一致的容量快照 | [列表与详情一致](internal/httpapi/detail_test.go#L87) · [K 模式容量变化](internal/httpapi/quota_test.go#L71) |
| 完成与取消 | [`service:endTask`](internal/service/completion.go#L23) | 模拟模式先取写锁。首次结束时，在同一事务内依次写入终态、释放已占槽位、重新调度，再提交。取消排队任务也重新调度 | [完成与取消竞争](internal/service/concurrent_completion_test.go#L19) · [写入失败回滚与重试](internal/service/fault_injection_test.go#L126) |
| K 模式派发与观测 | [`k8s:syncTask`](internal/k8s/dispatch.go#L30)<br>[`service:SyncTask`](internal/service/execution.go#L14) | 服务在写锁内重读任务，结合观测决定下一步。单个 worker 在锁外访问集群，创建 Job 后再交给服务核对并回写 | [派发与容器启动](internal/k8s/dispatch_test.go#L103) · [创建期间取消](internal/k8s/cancellation_test.go#L25) · [按 UID 记录观测](internal/service/execution_test.go#L50) |
| K 模式取消与重启 | [`service:syncCancellation`](internal/service/execution.go#L107)<br>[`k8s:directList`](internal/k8s/cancellation.go#L37)<br>[`k8s:enqueueActive`](internal/k8s/observer.go#L153) | 取消中仍占额度。绕过缓存直接列举，确认 Job 和 Pod 均已消失且本进程没有未返回的创建请求后才归还。重启同步后，RUNNING 和 CANCELING 任务重新入队 | [直接列举与额度归还](internal/k8s/cancellation_test.go#L247) · [取消中重启](internal/k8s/restart_test.go#L416) · [启动与周期扫描](internal/k8s/observer_test.go#L482) |

**平台的对账循环**走表中最后两行的入口，不调用 [`k8s:Reconcile`](internal/k8s/reconcile.go#L63)。在测试之外，只有可行性验证命令 [`k8s-gate reconcile`](cmd/k8s-gate/main.go#L83) 调用它，列举托管 Job，与期望清单比较，生成一次性只读对账报告。

## 技术选型

| 维度 | 选择 | 理由 | 放弃的方案（文档已记载） |
|---|---|---|---|
| 后端形态 | Go 模块化单体（单 Go 模块、标准库 `net/http` / `flag` / `slog` / `testing`） | 单实例即可在本地完成演示，任务状态与资源更新易于放在同一事务内；纯调度器与外围解耦并可被离线基准直接复用；优先使用标准库减少外部依赖 | `testify` 断言库与 `golangci-lint`（改用标准库 `testing`/`httptest` 与 `go.mod` 锁定的 `staticcheck`） |
| 数据存储 | 纯 Go 驱动的 SQLite（`modernc.org/sqlite`，单连接 + WAL + `BEGIN IMMEDIATE`） | 本地持久化，省去单独部署数据库；纯 Go 驱动使构建和运行无需 C 编译器；单连接配 `BEGIN IMMEDIATE` 与进程内写锁保证写事务串行化，连接封装在 `store` 内部便于后续独立调整 | SQLite `:memory:` 内存库（测试也不采用，因其不支持 WAL、行为与真实文件不同）；读写分离连接池（暂不拆分，待确有并发读需求时仅在存储层内调整） |
| 前端技术栈 | React + TypeScript（strict）+ Vite + Ant Design + TanStack Query | Vite 提供开发代理与静态构建；TanStack Query 管理服务端查询、轮询和失效刷新；Ant Design 覆盖表格、表单、抽屉、提示与确认框（全部组件接入后 JS 产物约 1.06 MB / gzip 338 kB，本机托管可接受） | 前端路由 React Router 与独立任务详情页（确认详情在单页控制台抽屉中展示，出现独立 URL 需求后再加路由）；额外状态管理库与测试 mock 库 MSW（前端测试通过注入桩 `fetch` 模拟后端） |
| 接口契约 | [api/openapi.yaml](api/openapi.yaml) + `openapi-typescript` + `openapi-fetch`，Go 端手写并用 `kin-openapi` 契约测试 | 契约作为前后端唯一事实来源，前端调用路径、参数与响应受生成类型约束，Go 端真实路由响应在测试中按同一契约校验，防止契约与实现漂移 | `oapi-codegen` 生成 Go 服务端代码（Go handler 与类型保持手写）；Spectral 与 Redocly 校验工具 |
| 默认调度策略 | 可运行优先（`runnable-first`）+ Best Fit（`best-fit`），支持启动参数切换 | 离线调度基准在 `4+2` 和 `8+8+4+2` 两种拓扑、5 个固定种子上表明：可运行优先相对严格先来在平均等待、最大等待与全部完成用时三项均更短；Best Fit 在 `8+8+4+2` 的平均等待上 5 个种子均优于 First Fit，其余指标无一致差异。详见[离线调度基准证据](docs/evidence/scheduling-benchmark.md#策略取舍与适用边界) | 作为默认策略的严格先来 `strict-fifo`（三项等待与完成指标均劣于可运行优先）、First Fit（较大拓扑平均等待劣于 Best Fit 且依赖节点命名顺序），以及在线维护节点保护预留（仅离线基准比较，相对可运行优先无一致优势） |
| 深入方向 | 可选的 Kubernetes 执行模式，保留模拟模式为默认 | Kubernetes 可行性验证六项条件全部通过，平台接入集群可直接验证 Job 派发、观测、取消与对账，同时保留模拟模式保障无集群复现，见 [ADR-0001](docs/adr/0001-kubernetes-execution-mode.md) | 仅做节点保护参数扫描与只读集群观察的替代方案（平台本身不接触集群，验证通过后放弃）；两条方案同时实现（预算不足且留下两套集群代码） |

## 测试方法

按需求或验收场景查找测试位置、复现命令和覆盖范围，见[验证对照表](docs/verification.md)。下表列出各命令所需的环境。

| 命令 | 覆盖范围 | 所需环境 |
|---|---|---|
| `make test` | Go 竞态测试（`go test -race ./...`，含调度、存储、服务并发与重启、HTTP 契约测试、Job 映射金标准与文档一致性测试、Kubernetes 模式的模拟客户端与启动测试、依赖方向测试）、前端 Vitest 组件测试、植入缺陷判定测试、Job 集群实验离线判据测试、平台 kind 实测的 HTTP 轮询期限和清理回归测试、E2E 启动脚本中断测试 | Go、Node.js（已执行 `make deps`）、Bash、CGO 及 C 编译器（如 GCC）；无需浏览器、Docker 或集群 |
| `make check` | `gofmt`、`go vet`、`staticcheck`、前端 ESLint / Prettier / `tsc`、`make test`，以及重新生成 `web/src/api/schema.d.ts` 并检查无未提交差异 | 同 `make test`，另需 Git |
| `make smoke` | 构建前后端，以临时数据库和本机临时端口验证 `/`、`/healthz`、`/api/system` 及 SIGTERM 正常退出 | Go、Node.js、Bash、`curl`；无需 C 编译器、浏览器、Docker 或集群 |
| `make e2e` | Playwright 驱动无头 Chromium 在真实平台上验证 AC-01 至 AC-04 和申请 0 个 GPU 的字段错误（缺少产物时自动构建） | Go、Node.js、Bash，并先执行 `npm --prefix web run e2e:install` 安装无头 Chromium（Linux/WSL2 装系统库可能需 `sudo`） |
| `make image` 后运行 `make smoke-image` | 在本机临时端口核对健康状态、Git 版本和首页，确认容器正常退出，再用同一命名卷重建容器，按原 ID 查回任务。结束时清理容器和卷 | 本机 Docker、Git、Node.js、Bash、`curl`。先在同一工作区运行 `make deps` 和 `npm --prefix web run build` 生成首页，已运行 `make smoke` 可复用其产物 |
| `make bench-sched` | 复用在线调度器在内存中重放人工算例及两种拓扑、5 个种子的随机负载，输出 Markdown 调度基准报告 | Go；无需启动平台、C 编译器、浏览器或集群 |
| `node scripts/task-reliability.mjs` | 在临时工作树中复跑四种植入缺陷实验（约 9 分钟），见[任务可靠性验证证据](docs/evidence/task-reliability.md) | Git、Go、Node.js、CGO 及 C 编译器；无需前端依赖、浏览器或集群 |
| `KUBECONFIG="$PWD/.local/k8s-gate.kubeconfig" scripts/kind/test-design.sh "$(date +%Y%m%d%H%M%S)"` | 在本地专用 kind 集群上复跑 Job 截止时间、终止宽限与删除保护实验（约 9 分钟），先按[Kubernetes 可行性验证证据](docs/evidence/k8s-gate.md#从零复跑)建群，见[Job 集群实验证据](docs/evidence/k8s-design.md#环境与复跑) | Docker、kind、kubectl（专用 `kind-mini-ai-gate` 上下文）、Node.js、Bash |
| `KUBECONFIG="$PWD/.local/k8s-gate.kubeconfig" scripts/kind/test-dispatch.sh "$(date +%Y%m%d%H%M%S)"` | 在本地专用 kind 集群上以 Kubernetes 模式和临时数据库启动平台，通过 HTTP 复跑额度放行、派发、成功回写、等待超时失败和取消（约 6 分钟）。要求命名空间内没有平台托管对象，先按[本机 Kubernetes 模式](#本机-kubernetes-模式)建群并执行 `make build`，离线核对与重放命令见[平台 kind 实测](docs/evidence/k8s-dispatch.md#复跑) | Docker、kind、kubectl（专用 `kind-mini-ai-gate` 上下文）、Go、Node.js、Bash |
| `KUBECONFIG="$PWD/.local/k8s-gate.kubeconfig" scripts/kind/test-restart.sh "$(date +%Y%m%d%H%M%S)"` | 按[本机 Kubernetes 模式](#本机-kubernetes-模式)准备专用集群，单独运行。脚本先在停机后注入数据库状态，验证重启时认领未结束的原 Job。再强制中断平台，待另一 Job 完成、TTL 到期后重启，核对回写、额度和排队任务放行。最后从集群删除运行中的托管 Job，观察平台取消和额度归还（共约 7–8 分钟）。见[重启实测](docs/evidence/k8s-reconcile.md#复跑) | Docker、kind、kubectl（专用 `kind-mini-ai-gate` 上下文）、Go、Node.js、Bash |

[CI 工作流](.github/workflows/ci.yml) 在每次 PR 和推送到 `main` 时依次执行 `make deps`、`make check`、`make smoke`、`npm --prefix web run e2e:install`、`make e2e`、`make image` 和 `make smoke-image`，无需 Kubernetes 集群。更多命令见 `make help` 和[使用指南](docs/guide.md#数据库重置与日常维护)。

### 演示脚本

**一键运行**　按[本地工具链](#本地工具链)准备环境并执行 `make deps` 后，在仓库根目录运行：

```sh
make demo
```

脚本用两个独立的临时数据库和本机临时端口，先连续执行 [AC-01 至 AC-06](docs/requirements.md#3-六个必测场景)，再演示资源碎片。每步打印预期和实际，全部匹配时退出码为 0。结束或中断时自动关闭临时平台并清理数据库。缺少二进制或首页时自动构建，修改源码后请先运行 `make build`。

**同步看控制台**　用空库启动本地平台或 Docker 容器，打开[控制台](http://localhost:8080/)，另开终端在仓库根目录用 Node.js 24+ 执行：

```sh
node scripts/demo.mjs --url http://127.0.0.1:8080
```

默认连续执行六场景。最后全局空闲 4 个 GPU，B 在 `node-b` 运行，C 已取消。页面每 5 秒刷新一次。只演示碎片时，请**另用一个空库**启动平台，再执行 `node scripts/demo.mjs --url http://127.0.0.1:8080 --scenario fragmented`。

`--url` 会保留演示任务。若已有任务、拓扑不是 `node-a:4,node-b:2` 或策略不是可运行优先与 Best Fit，脚本会在写入前退出。演示期间请勿同时修改任务。两种用法都通过 Node.js 内置的 `fetch` 直连平台，无需 `curl` 或 `jq`。

## Kubernetes 设计

[Kubernetes 设计说明](docs/k8s-design.md#摘要)在开篇摘要中简答 REQ-008 的五个问题并给出平台与 `kube-scheduler` 分工图，正文附详细说明及与 `internal/jobmanifest` 金标准逐字节核对的[独立 Job YAML 示例](docs/k8s-design.md#独立示例)（平台派发托管 Job 时使用同一映射）。选择增加可选 Kubernetes 执行模式的决策记录见 [ADR-0001](docs/adr/0001-kubernetes-execution-mode.md)，集群实测证据见[Kubernetes 可行性验证证据](docs/evidence/k8s-gate.md)、[Job 集群实验证据](docs/evidence/k8s-design.md)、[平台 kind 实测](docs/evidence/k8s-dispatch.md)与[重启对账实测](docs/evidence/k8s-reconcile.md)。

## AI 使用说明

我负责需求决策、规格审定和验收，AI 协助拆分任务、实现和测试，再由另一模型独立审查。[AI 使用说明](docs/ai-usage.md)以任务完成后如何归还 GPU 槽位为例介绍分工，并记录两次 CI 超时等问题的发现、修复和核验过程。

## 已知限制与未完成项

### Kubernetes 执行模式的限制

本模式只支持本机启动，容器中不支持。kind 实测使用模拟 GPU，未验证真实设备。[重启实测](docs/evidence/k8s-reconcile.md#判定与证据边界)覆盖了已记录 UID、停机期间成功结束的任务。对于未在删除中的同名 Job，[数据库状态注入](docs/evidence/k8s-reconcile.md#s1-数据库状态注入)验证了平台在 Job 结束前认领原 UID。实测未在创建与回写之间的真实窗口强杀平台。[外部删除实测](docs/evidence/k8s-reconcile.md#008-外部删除)中，Pod 继续运行，Job 未出现终态条件。任务保持 RUNNING 和原额度，用户取消后变为 CANCELED，只归还一次，未重新派发。未记录 UID 且已在删除中的同名 Job 的恢复顺序和其他崩溃点只有[客户端测试](docs/evidence/k8s-reconcile.md#客户端重启测试)。

| 情形 | 对任务和资源的影响 |
|---|---|
| 容量与排队 | 平台按节点可分配量放行，集群选择节点。容量下降时保留已放行任务，剩余额度最低为 0。没有合格节点时仍接受申请。节点恢复后，超过最大单节点容量的任务会因总量不足排队，直至扩容或取消。严格先来时还会阻塞后续任务。 |
| 节点被 cordon | `spec.unschedulable` 不影响平台的合格节点判定，节点容量仍计入可分配总量，并参与计算最大单节点提交上限。若只有这些节点能容纳请求，Pod 会 Pending，任务仍占用额度。等待与运行共用「运行秒数 + 60 秒」的截止时间，等待过久会以 `DeadlineExceeded` 失败，回写后归还额度。 |
| 创建请求超时后 Job 才出现 | 若创建晚于取消时的直接列举，额度可能已归还，账面剩余量暂时高于集群实际空闲量。kube-scheduler 按真实可分配量调度，不会物理超分，但新放行的 Pod 可能 Pending 直至超时失败。平台首次观测到迟到的 Job 后尝试删除，失败时退避重试。此情形未经集群实测。 |
| 取消与完成竞争 | 以本地 SQLite 先提交的决定为准。取消先提交，即使 Job 已成功，任务也按已取消结束，清理后归还一次额度。结果先提交则保留结果，取消返回 409。只有[单进程 SQLite 并发测试](internal/service/quota_cancellation_test.go)，未在集群复现。 |
| 执行轮次与重派 | 本期轮次恒为 1。已记录 UID 后，Job 失败或被外部删除都不重派。失败回写后归还额度，外部删除且没有结果时保留额度。尚未记录 UID 时，同名 Job 消失会让仍为 RUNNING 的任务重新执行，见[人工恢复](#人工恢复)。 |
| 重启时修改运行秒数 | 平台按名称与三个归属标签认领未在删除中的旧 Job，不比较 spec。旧 Job 沿用原来的运行秒数和截止时间，继续占用原任务的额度。 |
| 停机期间 Pod 被清理 | 详情保留停机前最后观测的 Pod 阶段和节点。任务已完成时仍可能显示 Pod Running，不影响任务状态、结束事件和额度。 |
| 列举或监听失败 | `410 Expired` 后重新列举并恢复监听。`503` 等错误可能延迟同步，首次同步超时则启动失败。取消时直接列举失败会保留额度并重试。以上错误仅通过模拟客户端的[首次同步与监听测试](internal/k8s/observer_test.go)和[取消时的直接列举测试](internal/k8s/cancellation_test.go)验证。 |
| 周期对账与退避 | 启动时将 RUNNING 和取消中任务入队，首次列举也会为托管对象入队。之后每 60 秒扫描一次活动任务，worker 出错按 client-go 默认指数退避重试。观测延迟可能延后归还，重复对账不会重复归还。 |

### 人工恢复

下列两种情形都会保留额度，可能阻塞排队任务，不会因此超发。平台不会清理非托管对象。[客户端重启测试](docs/evidence/k8s-reconcile.md#客户端重启测试)验证了恢复顺序和反向操作的后果。**以下人工 PATCH 命令未在集群实测**，操作前须核对平台、集群上下文和命名空间。

**已记录 UID，Job 被外部删除。** 如果任务仍是 `RUNNING`，且 Job 已消失或正在删除又没有终态条件，在控制台取消任务即可。平台清理残留的托管 Job 和删除保护，直接列举确认 Job、Pod 均已消失后变为 `CANCELED`，归还一次额度。若曾用 `--cascade=orphan` 删除 Job，需核对归属后手动删除残留的 Pod，即使它们已结束也会阻塞取消。

**未记录 UID，同名 Job 已在删除中。** 创建后、记录 UID 前中断，停机超过运行秒数加 TTL（默认约 6 分钟）时可能遇到。此时 `execution.jobUid` 为 `null`，平台拒绝认领该 Job，持续退避重试。**必须先取消，再移除删除保护。顺序反了，Job 消失后平台会为仍处于 RUNNING 的任务重新创建 Job，再执行一次。**

以下各步在同一个 Bash 中逐步执行，示例使用[本机 Kubernetes 模式](#本机-kubernetes-模式)的地址和配置。

1. 将 `id` 换成任务 UUID，向平台发起取消。必须明确收到 HTTP **202**。请求失败或响应丢失时停止操作，可以幂等重发取消。仍在取消中时，重复请求返回 202 和 `changed=false`。

   ```bash
   id='<任务 UUID>'
   url="http://127.0.0.1:8080/api/tasks/$id"
   curl -sS -i -X POST "$url/cancel"
   ```

2. 收到 202 后，重新查询任务。只有 `id` 一致、`status` 为 `CANCELING`、`execution.jobUid` 仍为 `null` 时才能继续。查询失败、响应丢失或状态不符均须停止。重发取消后也要重新查询。

   ```bash
   curl -fsS "$url"
   ```

3. 核对 `execution.jobName` 与 Job 的 `metadata.name` 均为下方的 `job`，`deletionTimestamp` 非空。检查 `mini-ai-platform.io/` 下的三个标签，`managed-by` 为 `mini-ai-platform`，`task-id` 为该任务 UUID，`round` 为字符串 `1`。记录该对象的 `metadata.uid` 和 `mini-ai-platform.io/result-sync` 在 `metadata.finalizers` 中从 0 开始的下标。任一项不符或缺失就停止。

   ```bash
   job="mini-ai-t${id}-r1"
   k=(kubectl --context kind-mini-ai-gate -n mini-ai-gate)
   "${k[@]}" get job "$job" -o json
   ```

4. 填入上一步核对的 UID 和下标。JSON Patch 会先逐项校验，再只移除平台的保护项。若校验失败，停止并重新核对，保留其他控制器的 finalizer。

   ```bash
   job_uid='<刚核对的 Job UID>'
   index='<保护项下标>'
   "${k[@]}" patch job "$job" --type=json --patch-file=/dev/stdin <<PATCH
   [
     {"op":"test","path":"/metadata/uid","value":"$job_uid"},
     {"op":"test","path":"/metadata/labels/mini-ai-platform.io~1managed-by","value":"mini-ai-platform"},
     {"op":"test","path":"/metadata/labels/mini-ai-platform.io~1task-id","value":"$id"},
     {"op":"test","path":"/metadata/labels/mini-ai-platform.io~1round","value":"1"},
     {"op":"test","path":"/metadata/finalizers/$index","value":"mini-ai-platform.io/result-sync"},
     {"op":"remove","path":"/metadata/finalizers/$index"}
   ]
   PATCH
   ```

5. 等待 Job 和关联 Pod 消失，再用 `curl -fsS "$url"` 确认任务已是 `CANCELED`。平台直接列举确认清空后才归还额度。即使原 Job 带 `Complete=True`，最终也按已取消记录。

### 其他限制

- **SQLite 轮询与写入并发读延迟（未测量）**：模拟模式的任务可靠性验证覆盖了单机并发完成/取消、事务回滚、重启恢复和四种植入缺陷，但未测量多客户端轮询与写入并发时的 SQLite 读延迟，也未覆盖进程强杀、断电、并发提交及 HTTP/页面层并发（见[任务可靠性验证证据](docs/evidence/task-reliability.md#未验证项)）。
  - **原因**　当前存储使用单连接 SQLite 简化写串行化。Kubernetes 模式的观测写入只在 Job、Pod 状态变化时发生，并由单个 worker 串行执行，写入频率有上限，因此不再安排这项实验。
  - **风险**　在大量历史任务和高频轮询叠加持续写入时，单连接可能抬高查询读延迟。
  - **下一步**　不安排。若出现明显的读延迟，可按 10,000 项任务、1 个写入者、3 个每秒轮询读者、60 秒、目标 P95 低于 100 ms 的方案测量；若需改用多连接或只读连接池，重新验证并发终态一致性。
- **离线调度基准的适用边界**：离线基准使用固定负载参数与 5 个随机种子，负载不含取消，节点保护仅供离线比较，First Fit 结果依赖按容量降序的节点命名顺序（见[离线调度基准证据](docs/evidence/scheduling-benchmark.md#策略取舍与适用边界)）。
  - **原因**　基准目标是为默认策略提供确定、可复现的对比依据，而非模拟全部生产流量特征。
  - **风险**　在高频取消、不同申请量分布或不同节点命名顺序下，策略相对表现可能发生变化。
  - **下一步**　继续通过启动参数支持切换队列与放置策略，后续按需扩展含取消与多样负载分布的基准场景。
- **饥饿**：默认的可运行优先会越过放不下的队头，先放行后到的小任务。小任务持续到达时，申请 GPU 多的大任务可能长期等待。
  - **原因**　在线平台没有优先级、按等待时长老化或预留节点，队列规则只决定能否越过队头，不限制队头的等待时长。
  - **风险**　离线基准在 4+2 拓扑、负载强度 ρ=0.8 时，取 5 个种子中大任务（申请 4 个 GPU）最长的一次等待：严格先来为 241.412 秒，可运行优先为 201.075 秒，节点保护为 133.608 秒（见[离线调度基准证据](docs/evidence/scheduling-benchmark.md#大任务等待)）。节点保护也没有等待上限，等待阈值只决定何时可以设立预留。
  - **下一步**　节点保护相对可运行优先，在两种拓扑的平均等待、最大等待和全部完成用时上都没有一致优势，随机负载也只测了 20 秒一种阈值，因此在线没有启用。后续可按等待时长老化提升排队任务的次序，或在含取消的负载下重新比较阈值后在线启用节点保护。
- **运行平台覆盖范围**：本地工具链与测试目前仅在 Linux 和 WSL2 上验证，macOS 与原生 Windows 尚未实测。
  - **原因**　开发与 CI 环境均为 Linux/WSL2，缺少 macOS 与原生 Windows 的实测环境。
  - **风险**　在 macOS 或原生 Windows 上执行 shell 脚本、路径操作或安装 Playwright 浏览器依赖时可能遇到兼容性差异。
  - **下一步**　Windows 推荐使用 WSL2 或 Docker 路径；文档持续如实标明 macOS 未验证。

## 更多文档

- [使用指南](docs/guide.md) — 安装细节、接口速览、完整操作走查、节点拓扑配置、调度策略、双终端开发与维护
- [项目需求基线](docs/requirements.md) — MUST / COMMITTED / OPTIONAL 需求与六个必测场景
- [系统架构](docs/architecture.md) — 决策状态、模块边界、一致性不变量与 Kubernetes 执行模式约束
- [目录规划](docs/project-structure.md) — 目录职责与文件归属判断
- [领域词表](GLOSSARY.md) — 项目统一术语定义
- [ADR-0001：增加可选的 Kubernetes 执行模式](docs/adr/0001-kubernetes-execution-mode.md)
- 实验证据：[任务可靠性验证证据](docs/evidence/task-reliability.md) · [离线调度基准证据](docs/evidence/scheduling-benchmark.md) · [Kubernetes 可行性验证证据](docs/evidence/k8s-gate.md) · [Job 集群实验证据](docs/evidence/k8s-design.md) · [平台 kind 实测](docs/evidence/k8s-dispatch.md) · [重启对账实测](docs/evidence/k8s-reconcile.md)
