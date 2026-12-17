# 目标目录与文件归属

[仓库入口](../README.md) · [项目需求](requirements.md) · [系统架构与路线门禁](architecture.md) · [任务跟踪](agents/issue-tracker.md) · [领域与决策](agents/domain.md)

## 1. 如何使用这份规划

**先确认职责，再决定文件位置。** 判断文件归属时查 §3，启用条件目录时查 §4，需要调整长期结构时查 §5。当前实现以仓库文件和测试为准。

§2 的目标树展示一种可行布局。规划外的功能优先复用现有模块。确有独立职责时，可在遵守依赖边界的前提下按需新增目录。不要按树批量生成空目录、未启用的路由、接口、迁移或模拟实现。

| 级别 | 约束范围 | 怎样调整 |
|---|---|---|
| Required · 必须遵守 | 根目录单 Go 模块、前后端边界、调度器纯计算、数据一致性、统一 HTTP 契约位置 | 发现冲突时先核对当前有效决策。改变边界时同步受影响的文档与验证 |
| Preferred · 推荐 | 包内文件划分、页面组织、具体命名、按业务划分的请求封装 | 优先沿用已有结构。允许按票合并、拆分或重命名同一职责内的文件 |
| Proposed · 待定 | 静态资源最终打包方式、额外页面和相关实验 | 可先用原型验证。证据不足时保持待定，选定后再纳入正式目录 |

以下标记说明**建立时机**，与约束级别分开。`[初]` 随模板提供，`[选]` 需求出现再建，`[K]` 或 `[S]` 仅在相应路线落地（已选路线 K，`[S]` 项不再建立），`[产]` 为本地产物，`[本地]` 为可选的个人资料。后两类由 Git 忽略。未标记项按功能逐步建立。示例文件名均可调整。

## 2. 完整目标树

```text
mini-ai-computing-platform/
├── AGENTS.md                           [初] 按需查阅文档与协作约定
├── README.md                           [初] 当前状态、环境、启动与验证
├── GLOSSARY.md                         [初] 统一领域含义
├── .gitignore                          [初] 排除本地数据，保留规格与票
├── .dockerignore                       [初] 控制构建上下文
├── .nvmrc                              本地开发与 CI 共用的 Node.js 版本
├── go.mod                              根模块、CI 使用的 Go 版本与工具依赖
├── go.sum                              Go 依赖校验
├── Makefile                            本地和 CI 共用命令
├── Dockerfile                          多阶段构建
├── .github/
│   ├── pull_request_template.md         变更范围、关联需求或票据、验证与局限
│   └── workflows/
│       ├── ci.yml                      无集群基线
│       └── kind.yml                    [选] 单独触发的集群验证
├── .scratch/                           按功能跟踪规格与工单
│   ├── platform-bootstrap/             工程基线
│   ├── task-lifecycle/                 功能名示例
│   │   ├── spec.md
│   │   └── issues/
│   │       ├── 01-submit-task.md
│   │       ├── 02-queue-on-shortage.md
│   │       └── 03-release-and-readmit.md
│   ├── scheduling-policy/
│   ├── web-console/
│   ├── scheduling-benchmark/
│   └── k8s-integration/                按选定路线编写
├── docs/
│   ├── requirements.md                 [初] 项目承诺、验收场景和待定事项
│   ├── architecture.md                 [初] 设计边界、运行与验证
│   ├── project-structure.md            [初] 目录规划与演进规则
│   ├── agents/
│   │   ├── domain.md                   [初] 词表与决策约定
│   │   ├── issue-tracker.md            [初] 规格与票据的本地工作流
│   │   └── triage-labels.md            [初] 任务分流
│   ├── adr/                            [选] 记录首条架构决策时创建
│   │   └── 0001-slot-ledger.md         [选] 编号示例
│   ├── verification.md                 需求、命令、结果和缺口
│   ├── k8s-design.md                   五项设计问题与示例清单
│   ├── ai-usage.md                     AI 协作与实际核验
│   └── evidence/                       脱敏后的门禁和实验记录
├── api/
│   └── openapi.yaml                    对外 HTTP 契约
├── cmd/
│   ├── platform/main.go                平台进程、命令行参数解析与依赖组装
│   ├── bench-sched/main.go             离线调度基准
│   └── k8s-observer/main.go            [S] 环境允许时的只读观察器
├── internal/
│   ├── config/                         REQ-012 引入拓扑配置时建立
│   │   ├── config.go                   参数、模式与默认值
│   │   ├── topology.go                 拓扑输入与校验
│   │   └── k8s.go                      [选] 集群连接参数
│   ├── domain/
│   │   ├── task.go                     状态机与业务规则
│   │   ├── node.go                     节点和槽位
│   │   ├── sync_state.go               [K] 同步状态和执行轮次
│   │   └── task_test.go
│   ├── scheduler/
│   │   ├── scheduler.go                纯调度轮与决策
│   │   ├── placement.go                Best Fit、First Fit
│   │   ├── queue.go                    可运行优先、严格先来、保护
│   │   ├── scheduler_test.go
│   │   └── invariants_test.go          独立不变量检查
│   ├── service/
│   │   ├── tasks.go                    提交、完成、查询
│   │   ├── cancel.go                   取消，K 增加异步收尾
│   │   ├── cluster.go                  集群读视图
│   │   ├── dispatch.go                 [K] 额度放行与派发编排
│   │   ├── sync.go                     [K] 集群观测、终态写回
│   │   ├── reconcile.go                [K] 双写恢复和取消对账
│   │   ├── tasks_test.go
│   │   └── reconcile_test.go           [K] 重启和竞争窗口
│   ├── store/
│   │   ├── sqlite.go                   连接配置与 schema 版本读取
│   │   ├── migrate.go                  嵌入迁移目录，按版本执行迁移
│   │   ├── tasks.go                    持久化任务与历史
│   │   ├── topology.go                 模拟拓扑对账
│   │   └── migrations/
│   │       ├── README.md               迁移约定
│   │       ├── 001_init.sql            首个业务迁移示例
│   │       └── 002_k8s_sync.sql        [K] 如需扩表，编号接续实际迁移
│   ├── httpapi/
│   │   ├── router.go                   路由组装与 API 分流
│   │   ├── middleware.go               请求日志和 panic 恢复
│   │   ├── static.go                   同端口提供首页和静态资源
│   │   ├── tasks.go                    任务请求与响应
│   │   ├── cluster.go                  集群请求与响应
│   │   ├── router_test.go              系统信息、健康检查与静态资源
│   │   └── contract_test.go            真实路由与 HTTP 契约
│   ├── bench/
│   │   ├── simulation.go               事件队列与虚拟时钟
│   │   ├── metrics.go                  统计与报告
│   │   ├── scan.go                     [S] 参数扫描
│   │   └── testdata/                   固定种子、人工算例
│   ├── jobmanifest/
│   │   ├── builder.go                  任务到 Job 的离线映射
│   │   ├── export.go                   YAML 导出
│   │   ├── builder_test.go
│   │   └── testdata/                   人工审核的清单
│   └── k8s/                            实际连接集群时建立
│       ├── client.go                   客户端初始化
│       ├── nodes.go                    节点资格和资源观测
│       ├── informer.go                 Node、Job、Pod 变化
│       ├── events.go                   集群事件查询
│       ├── jobs.go                     [K] 创建、认领核验、删除
│       ├── pods.go                     [K] 取消后的残留核查
│       ├── finalizer.go                [K] 移除平台删除保护
│       └── jobs_test.go                [K] 客户端行为
├── web/
│   ├── package.json
│   ├── package-lock.json
│   ├── tsconfig.json
│   ├── vite.config.ts
│   ├── index.html
│   ├── src/
│   │   ├── main.tsx                    应用挂载
│   │   ├── App.tsx                     全局 Provider 与页面装配
│   │   ├── SystemStatus.tsx            后端连接状态、平台与数据库版本
│   │   ├── router.tsx                  [选] 独立 URL 出现后引入
│   │   ├── layouts/
│   │   │   └── MainLayout.tsx          [选] 多页共用导航与布局
│   │   ├── pages/
│   │   │   ├── DashboardPage.tsx       首屏控制台
│   │   │   ├── TasksPage.tsx           [选] 任务列表页
│   │   │   ├── TaskDetailPage.tsx      [选] 详情独立访问
│   │   │   ├── ClusterPage.tsx         [选] 集群资源页
│   │   │   └── NotFoundPage.tsx        [选] 未匹配页面
│   │   ├── features/
│   │   │   ├── tasks/
│   │   │   │   ├── TaskTable.tsx
│   │   │   │   ├── TaskSubmitForm.tsx
│   │   │   │   ├── TaskDetails.tsx     抽屉和详情页共享内容
│   │   │   │   ├── TaskStatusBadge.tsx
│   │   │   │   ├── useTasks.ts
│   │   │   │   └── TaskTable.test.tsx
│   │   │   └── cluster/
│   │   │       ├── NodeCard.tsx
│   │   │       ├── GpuSlots.tsx
│   │   │       └── useCluster.ts
│   │   ├── components/                 [选] 跨业务通用 UI
│   │   │   ├── EmptyState.tsx
│   │   │   └── ErrorState.tsx
│   │   ├── api/
│   │   │   ├── schema.d.ts             自动生成，提交 Git
│   │   │   ├── client.ts               请求、错误解码
│   │   │   ├── tasks.ts
│   │   │   └── cluster.ts
│   │   ├── lib/                        [选] 通用格式与时间函数
│   │   └── styles/global.css
│   ├── e2e/
│   │   ├── tasks.spec.ts
│   │   └── cluster.spec.ts
│   └── dist/                           [产] 正式构建产物
├── scripts/
│   ├── smoke.sh                        用构建产物验证同端口托管和优雅退出
│   ├── demo.sh                         六项 API 演示
│   ├── check-architecture.sh           可自动检查的架构约束
│   └── kind/                           仅对指定的测试集群执行
│       ├── up.sh
│       ├── setup-gpu.sh
│       ├── verify.sh
│       ├── e2e.sh                      [K] 创建、同步、取消与恢复
│       ├── experiments.sh              [S] 能运行的独立实验
│       └── clean.sh
├── deploy/
│   └── kind/
│       ├── cluster.yaml                集群声明
│       ├── namespace.yaml
│       └── manifests/                  手工实验的固定资源清单
└── .local/                             本地运行与个人资料，Git 忽略
    ├── references/
    │   └── PROJECT_CHARTER.md          [本地] 按需查阅的设计参考
    ├── data/                           [产] 数据库及相关文件
    ├── bin/                            [产] 编译产物
    ├── reports/                        [产] 原始实验输出
    └── notes/                          [本地] 私人草稿
```

Git 不跟踪空目录。`docs/adr/` 在记录首条决策时创建。测试默认放在被测代码旁，表中只列部分示例。

按用户能单独验收的行为划分 `.scratch/<feature>/`。一次释放后重新放行可以跨调度、存储和界面。一个模块也可以对应多份规格。可选参考里的 M 编号只用于查找讨论材料，不决定目录名、票数或开发顺序。

## 3. 文件归属判断

当前由 `cmd/platform/main.go` 解析命令行参数。等 REQ-012 需要拓扑配置时，再建立 `internal/config` 并将参数解析迁入该模块。

| 这张票改变什么 | 首先查看 | 联动检查 |
|---|---|---|
| 默认拓扑或单任务上限 | `internal/config` | 启动对账、提交校验与非默认拓扑测试 |
| 任务状态与合法操作 | `internal/domain` | 服务的副作用、HTTP 状态码与界面提示 |
| 放置、队头保护、排队原因 | `internal/scheduler` | 独立不变量检查、基准重放。浏览器展示服务返回值 |
| 释放后重调度、并发取消 | `internal/service` | 真实 SQLite 回滚、竞态和重启测试 |
| 数据结构与持久化 | `internal/store/migrations` | 新库、旧库升级、历史查询。handler 不写 SQL |
| 新增 HTTP 字段 | `api/openapi.yaml` | Go 映射和路由测试、生成类型、请求封装及消费组件 |
| 新增页面或 URL | `web/src/pages`、`router.tsx` | 通用布局、正式托管的深链接、前进后退与 404 |
| 任务表格、详情、刷新 | `web/src/features/tasks` | 同一组件由抽屉与独立页面复用。联动刷新集群资源 |
| 通用控件与工具 | `web/src/components`、`lib` | 出现跨业务复用时提取。通用组件不导入业务特性 |
| Job 规格变化 | `internal/jobmanifest` | 托管与独立实验清单分别核验，导出和创建共用映射 |
| 集群观测和状态恢复 | `internal/k8s` 读写对象，`internal/service` 判断业务结果 | 模拟客户端和真实集群分别验收 |
| 实验与部署 | `internal/bench` 放方法，`scripts/` 放动作，`deploy/` 放配置 | 可复现的结果精选至 `docs/evidence/`，原始输出留本地 |

前端调用方向为应用入口与路由装配页面，页面组合布局和业务功能，功能调用请求封装及通用组件。`features/` 不回引 `pages/`。两项业务的关联状态优先提升到它们共同的页面。只在有独立 URL 的需求出现时采用 React Router。基准报告先走命令行。

## 4. 条件目录的启用

| 能力 | 路线 K | 路线 S |
|---|---|---|
| 平台进程 | `cmd/platform` 组装可选集群执行器，保留模拟模式 | 同一入口只运行模拟模式 |
| 集群操作 | `internal/k8s` 读写 Job、监听事件和操作保护标记 | 集群可用时复用只读能力，`cmd/k8s-observer` 单独运行 |
| 状态与存储 | `domain` 定义同步状态。`service` 协调派发、取消、恢复。`store` 持久化 | 观察器不更新平台任务或数据库 |
| 调度研究 | 共用基准 | 在基准上增加 `scan.go` |
| 证据 | 创建、回写、取消与崩溃恢复 | 参数扫描、离线清单和条件允许的集群实验 |

门禁原型可用于验证两条路线的共同前提。原型通过后只合并选中路线需要的部分。已选路线 K，门禁原型的创建、认领与观察代码在实施 REQ-021 时按平台所需接口迁入 `internal/k8s`。迁移前保留 `cmd/k8s-gate`，以便复现门禁证据。单纯需要 Job YAML 时只引入离线映射。不为 K 单独创建常驻执行器进程。

## 5. 文档怎样跟着结构演进

| 变更 | 同一 PR 内更新什么 |
|---|---|
| 新词义或验收含义发生变化 | 只把已确认的词义写入 [根词表](../GLOSSARY.md)。更新相关需求、规格、票据与测试。可选本地资料无需同步 |
| 开展临时学习实验 | 验证方式和结果可记在任务单或实验笔记中。未改变长期职责或交付范围时，无需修改目标树或需求基线 |
| 在同一个包内拆分 `tasks.go` | 代码和测试即可。示例文件名无需逐一镜像 |
| 增加可分享的任务详情链接 | 更新路由、深链接测试和相关页面说明。若只是现有规划的落地，README 记录实际可用入口 |
| 增加长期模块或重新分配职责 | 更新此处的目录、归属表和架构中的依赖边界，移除失效指引 |
| 决定 K/S 或改变交付方式 | 将证据和选择写入架构，调整对应标记、测试和启动说明，核对未完成票据 |
| 难撤销、有取舍且未来难理解的选择 | 增写或替代一条 ADR，标明现行决策。普通文件变更不需要 ADR |

当前事实查代码和测试，项目范围查需求基线，模块边界查有效决策与架构，功能行为查已确认的规格及验收项。出现不一致时，先识别欠实现、文档过时或有意迁移。仅影响文件组织的偏差可就地调整，涉及行为或依赖边界的歧义需写清影响再决定。不要为了让测试变绿而改写需求。
