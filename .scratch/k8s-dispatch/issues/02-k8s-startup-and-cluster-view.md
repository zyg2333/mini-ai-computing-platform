# 02: K 模式启动与集群资源视图

**What to build:** 开发者在设置预览开关后，可以用 `--mode=k8s --kube-context=<上下文>` 把平台连到 kind 集群。平台检查命名空间，等 Job、Pod、Node 三种观测完成首次同步后才开始服务；任何一步失败，都在开始处理请求前拒绝启动，空库不写入执行模式。启动后，控制台的资源视图显示合格节点可分配总量、已放行额度（此时为 0）、剩余额度、最大单节点可分配量，以及节点表格和最近一次观测时间。节点 Ready 状态或可分配量变化后，视图随之更新。本票还不放行任务，也不派发。

**Blocked by:** 01

**Status:** resolved

规格：`.scratch/k8s-dispatch/spec.md`（启动与参数，包括合入规则与预览开关；观测、工作队列与同步中的 informer、容量重算工作项和首次同步；放行与额度容量模型中的合格节点；API 契约中的 `/api/cluster` 和 `/api/system`；控制台中的执行模式与资源视图；验收例 1、14 的资源视图部分、16；用户故事 1–10、15、16、58–61）

- [x] 新增 `--kube-context`（K 模式必填）、`--namespace`（默认 `mini-ai-platform`）、`--run-seconds`（默认 60，必须为正数并满足映射对截止时间的约束）。kubeconfig 按标准加载规则查找，不支持集群内配置。模拟模式忽略这些参数；K 模式忽略 `--nodes` 和 `--placement` 并记录日志，`--queue-policy` 照常生效
- [x] 预览开关：未设置 `MINI_AI_K8S_PREVIEW=1` 时，`--mode=k8s` 仍在打开数据库后拒绝启动并提示尚未就绪；设置后按 K 模式启动。README、`docs/guide.md` 和 `--help` 不提这个开关
- [x] K 模式的启动顺序按规格：核对执行模式 → 建立客户端并检查命名空间 → 启动 Job、Pod、Node 三种 informer，最多等 30 秒完成首次同步 → 从完整 Node 快照同步初始化容量（包括确实没有合格节点的情况） → 启动 worker → 监听端口。监听之前容量一定已初始化，不能以“尚未计算”的 0 触发“没有合格节点时不校验上限”的例外。空库沿用 `task-lifecycle-admission` 的规则，在监听成功后、开始处理请求前才写入执行模式。K 模式不做拓扑对账，也不保存拓扑
- [x] Node 事件只放入固定的“容量重算”工作项；worker 在三种 informer 都完成首次同步后才启动，从 Node lister 取完整快照，计算合格节点（Ready、带平台 GPU 节点标签、可分配 GPU 大于 0）的可分配总量和最大单节点可分配量，交给 `service`。事件处理函数不写数据库，也不调用 `service`
- [x] `/api/cluster` 按模式返回两种形态之一：模拟模式不变；K 模式返回额度汇总、节点列表（名称、Ready、是否合格、可分配 GPU）和最近一次观测时间。契约、生成类型、请求封装和路由测试同步
- [x] 控制台：K 模式下资源视图改为额度汇总加节点表格，并显示观测时间；系统设置中的放置规则显示为“由集群选择”。模拟模式的槽位网格和系统设置不变
- [x] 收到 SIGTERM 时，先停止 worker 和 informer，再关闭数据库
- [x] 测试：
  - 验收例 1：不传 `--kube-context`、命名空间不存在、30 秒内首次同步未完成、端口已被占用，四种情况都不写入执行模式，之后同一个库可以用 `--mode=sim` 启动；另测已有库且有排队任务时首次同步超时，拒绝启动，没有任务被放行
  - 容量重算：用 fake clientset 改变节点的 Ready 状态、标签和可分配量，断言合格节点可分配总量和最大单节点可分配量的变化
  - 容量初始化：启动完成后、worker 尚未处理任何工作项时读取容量，结果与 Node 快照一致
  - 跨模式拒绝（用户故事 10）：模拟模式建立的库以 K 模式启动、K 模式建立的库以模拟模式启动，都拒绝启动，错误中包含数据库路径，数据库内容不变
  - 组件测试：K 模式的资源视图和“由集群选择”；模拟模式的快照不变
- [x] 开发者用预览开关在 kind 上自测一次启动和资源视图，命令和观察记在 Comments（不作为正式证据）
- [x] `make check`、`make smoke`、`make e2e` 通过；README 中 K 模式的状态按功能语言更新
- [x] 审查发现按 `agent-prompts.md` 第 6 节追加到本票 Comments，逐条写明实现者和发现者（A、B、C）

## Comments

- 来自 01：平台 informer 只与门禁共享命名空间和标签选择器的构造方式。平台使用配置的命名空间及托管者 `mini-ai-platform`，Node 用 `k8s.GPUNodeLabel` 过滤。门禁 `WatchResources` 忽略首次列举并在需要重新列举时退出。平台须处理首次同步，断流（含 410）后重新列举、入队并继续监听。

### 实现与验证

- 启动参数按模式校验：K 模式校验 `--namespace`（DNS-1123 label）和 `--run-seconds`（复用 `jobmanifest.ValidateRunSeconds`，加 60 秒截止余量不溢出），忽略 `--nodes`；模拟模式忽略这三个 K 模式参数，包括 K 模式会拒绝的取值。`--placement` 在两种模式下都校验，因为 `/api/system` 回显启动值，契约限定其枚举。`--nodes`、`--placement` 只在显式传入时记录 `flag ignored in k8s mode`。`--kube-context` 的必填检查在核对执行模式和预览开关之后，所以以 K 模式打开模拟库时仍先报告模式不一致。
- 启动顺序在 `cmd/platform/main.go` 中依次为：`Resume` 核对模式（K 模式只核对，不调度）→ 预览开关 → 建立客户端并检查命名空间（10 秒超时）→ `k8s.StartObserver` 等三种 informer 首次同步（默认 30 秒），并在返回前把完整 Node 快照的容量同步交给 `service.UpdateCapacity` → `RunWorker` → 监听。空库由监听成功后的 `Start` 写入执行模式；`Start` 在容量未初始化时拒绝写入。`observer.Stop` 在 `db.Close` 之后注册为 defer，所以先停 worker 和 informer、再关数据库。
- `internal/k8s` 的 informer 用 typed ListWatch，并标记客户端是否支持 WatchList；只与门禁共享 `observedScopes` 给出的命名空间和标签选择器。Node 事件只放入固定的容量重算项。合格节点按对象本身再核对一次标签，以免缓存中的旧对象贡献额度。fake clientset 的测试覆盖了这些情况：首次同步后、worker 运行前读到的容量与 Node 快照一致；Ready、标签、可分配量变化以及节点增删后都会重算；410 断流后重新列举并继续监听；首次同步超时拒绝启动；Stop 等待正在调用服务的 worker。
- 验收例 1（四种失败均不写入执行模式，之后可用 `--mode=sim` 启动；已有 K 库且有排队任务时首次同步超时，状态不变）和跨模式拒绝（双向，错误含数据库路径，库不变）在 `cmd/platform/kubernetes_test.go`。K 模式库的排队任务由测试直接写入存储，因为本票的 K 模式提交还没有额度口径。
- `/api/cluster` 改为 `oneOf`（SlotCluster、QuotaCluster），`/api/system` 注明 K 模式下放置规则不适用。生成类型、HTTP 契约测试和控制台组件测试同步更新。控制台在 K 模式下的概览为可分配总量、已放行额度、剩余额度、最大单节点可分配，加两项任务计数；资源区为节点表格（节点、Ready、可分配 GPU、合格），不合格行弱化，标题旁显示“观测于”；放置规则显示“由集群选择”。模拟模式的概览、槽位网格和启动设置不变。
- 未单独测试 SIGTERM 时 worker 先于数据库停止的顺序，依据是 defer 顺序和 `TestObserverStopWaitsForTheWorker`。
- `observedAt` 是最近一次根据 Node 快照重算容量的时间。Node informer 不做周期 resync，集群安静时这个时间只在 Node 事件到达时前进，可能比实际观测更旧。契约按此描述。
- Linux amd64，Go 1.27.5，Node.js 24.14.1。修复前后 `make check`、`make smoke`、`make e2e` 均通过。

### kind 自测（不作为正式证据）

2026-12-20 14:40–14:44（本地时间）。用 scratchpad 中独立的 `KUBECONFIG` 执行 `kind create cluster --name mini-ai-gate --image kindest/node:v1.37.0 --config deploy/kind/cluster.yaml`，再执行 `scripts/kind/setup-gpu.sh`，两个工作节点的可分配量为 4 和 2。没有写 `.local/reports/`，结束后删除了集群。

- 未设预览开关、命名空间 `mini-ai-platform` 不存在、`--kube-context=kind-kind`（不在该 kubeconfig 中）三种情况都在监听前以退出码 1 拒绝启动，错误中带数据库路径。
- 创建命名空间后，执行 `MINI_AI_K8S_PREVIEW=1 .local/bin/platform --db <临时库> --mode=k8s --kube-context=kind-mini-ai-gate --addr 127.0.0.1:18080 --web-dir web/dist --nodes=x:1 --placement=first-fit`。日志记录了两个被忽略的参数。`/api/cluster` 返回可分配总量 6、已放行 0、剩余 6、最大单节点 4，两个节点都合格。`/api/system` 返回 `mode=k8s`。
- 把 worker2 的 GPU 改为 3，约 6 秒后视图变为 7/4，等待的是 kubelet 更新 allocatable。去掉 worker 的 GPU 节点标签后，该节点在 1 秒内从列表消失，视图变为 3/3；恢复标签后回到 7/4。用 `docker pause` 暂停 worker2，约 53 秒后节点变为 NotReady，视图为 4/4，该行显示 NotReady、不合格；恢复后约 11 秒回到 7/4。
- 用 Playwright 截取 1280 和 390 宽度的页面。窄屏下发现表头被挤成竖排，已修复：只有节点名列可断行，其余列按内容取宽，窄屏下“可分配 GPU”表头在空格处折行。
- SIGTERM 后进程退出码为 0。用同一个库再次以 K 模式启动成功；以 `--mode=sim` 启动被拒绝，提示执行模式不一致，并给出数据库路径。

### 内部审查与修复

审查范围为 45c80d4..7238360，规范审查和规格审查各由一个子代理完成。

- 实现者 B，发现者 B（规格审查）。模拟模式会因 `--namespace`、`--run-seconds` 的非法值拒绝启动，K 模式也仍校验 `--nodes`，与“模拟模式忽略这些参数”“K 模式忽略 `--nodes`”不符。已先补失败测试再修复，改为按模式校验；`--placement` 因契约回显保留校验。
- 实现者 B，发现者 B（规格审查、规范审查）。K 模式已有库监听失败时，日志仍记录“startup scheduling committed before listen failure”，但该模式没有启动调度。已改为只在模拟模式记录。
- 实现者 B，发现者 B（规范审查）。契约写的是“前端按 `/api/system` 的 `mode` 判断”，而控制台优先按响应字段区分。已把契约改为“两种形态的必填字段互不相同，可按字段区分，与 `mode` 一致”。
- 实现者 B，发现者 B（规范审查）。`--kube-context` 的必填检查在入口和 `k8s.NewClient` 中重复，已只保留入口的检查；`NewClient` 对不存在的上下文（包括空串）仍会报错。剩余额度的“不小于 0”规则从 `service` 移到 `domain.ClusterCapacity.Remaining`，供票 03 的调度器复用。另外修了两处命名：循环变量遮蔽了 `flag` 包，测试辅助中的类型别名与 `useCluster` 中的 `Cluster` 重名。
- 实现者 B，提出者 B（规范审查）。首次提交的摘要以“按”开头，不是动词。为保持受审版本不变，没有改写历史，后续提交遵守。
- 留给后续票的事项见下节。本轮为 B 内部审查，未进行 A、C 外部审查。

### 后续工单

- 留给 03：K 模式的 `Resume` 只核对模式。容量由 `StartObserver` 在 `RunWorker` 和监听之前同步交给 `service.UpdateCapacity`。启动调度须在这之后、监听之前于写锁内执行，并恢复 K 模式监听失败时的调度日志（`cmd/platform/main.go` 现在只在模拟模式记录）。`UpdateCapacity` 现在每次都保存完整快照（包括只有节点列表或观测时间变化的情况），只在写锁内保存，不调度；容量变化触发的调度应比较合格节点可分配总量和最大单节点可分配量。`store.AdmittedGPUs` 和契约中 `QuotaCluster.admitted` 的描述只计 RUNNING，加入 CANCELING 后两处要一起改，并与调度器的已放行额度保持同一口径；剩余额度用 `domain.ClusterCapacity.Remaining`。K 模式的 `Submit` 现在用空拓扑的 `MaxNodeCapacity`，所有提交都返回 `limit` 为 0 的上限错误，须改为最近观测的最大单节点可分配量，并实现没有合格节点时的例外。K 模式概览中“已放行额度”紧挨 RUNNING 计数，RUNNING 改称“已放行”后两者要能区分。`servicetest.CheckInvariants` 按槽位核对，不适用于 K 模式库。
- 留给 04：`internal/k8s` 的工作项已经能表示任务 ID（`workItem`），但 Job、Pod informer 还没有事件处理函数，`processNext` 会直接 `Forget` 非容量项。04 须补上：Job 和 Pod 事件入队任务 ID、`TaskSync` 的按任务同步入口、首次同步后把 RUNNING 和 CANCELING 任务入队一次、每 60 秒扫描。`config` 已经按 K 模式校验 `Namespace` 和 `RunSeconds`，派发时作为映射参数传入。集群请求用 `internal/k8s/client.go` 的 10 秒 `requestTimeout`，按请求设置 context，不要设置 `rest.Config.Timeout`，否则会中断 watch。
- 留给 07：预览开关是 `cmd/platform/main.go` 中的 `previewEnv`，在 `observeCluster` 里检查。删除它时，一并删除测试中的 `t.Setenv(previewEnv, …)`，并把 `docs/guide.md` 和 README 中“`--mode=k8s` 尚未就绪，平台会拒绝启动”的说法改掉。kind 自测中，可分配量变化要等 kubelet 更新 allocatable（约 6 秒），节点暂停约 53 秒后才变为 NotReady，写证据脚本的等待条件时要考虑这两个时长。
