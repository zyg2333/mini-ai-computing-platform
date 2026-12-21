# 目录与文件归属

[仓库入口](../README.md) · [项目需求](requirements.md) · [系统架构](architecture.md) · [任务跟踪](agents/issue-tracker.md) · [领域与决策](agents/domain.md)

## 1. 如何使用

**先确认职责，再决定文件位置。** §2 说明各目录负责什么，§3 说明改动时先看哪里，§4 说明结构怎样演进。当前实现以仓库文件和测试为准。

规划外的功能优先复用现有模块。确有独立职责时，可在遵守依赖边界的前提下新增目录。按需求建立目录和文件，不要预先生成空目录、未启用的路由、接口、迁移或模拟实现。

| 级别 | 约束范围 | 怎样调整 |
|---|---|---|
| Required · 必须遵守 | 根目录单 Go 模块、前后端边界、调度器纯计算、数据一致性、统一 HTTP 契约位置、[单镜像交付](requirements.md#6-范围外与交付方式) | 发现冲突时先核对当前有效决策。改变边界时同步受影响的文档与验证 |
| Preferred · 推荐 | 包内文件划分、页面组织、具体命名、按业务划分的请求封装 | 优先沿用已有结构。允许按票合并、拆分或重命名同一职责内的文件 |
| Proposed · 待定 | 额外页面和相关实验 | 可先用原型验证。证据不足时保持待定，选定后再纳入正式目录 |

## 2. 目录职责

`[选]` 表示出现对应需求时建立，`[产]` 表示 Git 忽略的本地产物。未标记项已存在或随所属功能建立。包内的文件划分由实现决定。

```text
mini-ai-computing-platform/
├── AGENTS.md、README.md、GLOSSARY.md   协作约定、复现入口、领域词表
├── Makefile                           本地和 CI 共用命令
├── Dockerfile                         多阶段构建，将平台二进制与前端静态资源分别复制到运行镜像
├── .github/                           PR 模板与无集群 CI。kind 验证只在本地按脚本运行
├── .scratch/<feature>/                功能规格 spec.md 与票据 issues/
├── api/openapi.yaml                   对外 HTTP 契约
├── cmd/
│   ├── platform/                      平台进程，加载配置并组装依赖
│   ├── bench-sched/                   离线调度基准入口
│   └── k8s-gate/                      门禁入口。调用 jobmanifest 构造身份，自行组装实验 Job，调用 internal/k8s 复跑证据
├── internal/
│   ├── config/                        命令行参数解析与校验，包括拓扑、策略与执行模式
│   ├── domain/                        任务、节点、槽位、合法状态转换及执行观测与动作类型
│   ├── scheduler/                     纯调度器：队列规则、放置规则、排队原因。节点保护仅供基准
│   ├── service/                       写锁、事务编排、重调度、按任务同步执行信息、重启恢复与拓扑对账
│   ├── store/                         SQLite 连接、迁移与持久化
│   ├── httpapi/                       路由、中间件、静态资源与契约测试
│   ├── bench/                         随机负载、虚拟时钟、事件重放、指标与 Markdown 报告。RandomSeeds() 提供固定种子，testdata 放人工算例
│   ├── jobmanifest/                   任务到 Job 的映射，派发与 REQ-008 示例共用
│   └── k8s/                           Job 创建与认领、门禁删除保护移除、观测与只读对账；平台的集群连接、informer 与单 worker 工作队列（处理容量重算和任务派发与观测）
├── web/
│   ├── src/api/                       契约生成的类型（提交 Git）与请求封装
│   ├── src/features/                  按业务划分的组件与数据钩子，如 tasks、cluster
│   ├── src/components/、src/lib/      跨业务复用的控件与工具
│   ├── src/pages/、src/router.tsx     [选] 出现独立 URL 需求时建立
│   ├── e2e/                           AC-01 至 AC-04 主路径及 AC-06 中申请 0 个 GPU 的字段错误
│   └── dist/                          [产] 前端构建产物
├── scripts/                           本机与容器冒烟、E2E 启动与中断测试、植入缺陷实验、演示脚本。kind/ 下为集群实验脚本
├── deploy/kind/                       kind 集群声明与实验清单
├── docs/
│   ├── requirements.md、architecture.md、project-structure.md
│   ├── guide.md                       操作走查、配置与本地开发指南
│   ├── images/                        控制台与文档截图
│   ├── adr/                           难以撤销的决策及理由
│   ├── agents/                        技能使用的任务跟踪与领域文档约定
│   ├── evidence/                      精选的实验证据
│   └── k8s-design.md、ai-usage.md、verification.md   交付文档
└── .local/                            [产] 本地数据、编译产物与原始实验输出
```

依赖方向测试随 `make check` 运行。[调度器测试](../internal/scheduler/dependencies_test.go)限制非标准库依赖为 `internal/domain`，并禁止 `database/sql` 和 `net/http`。[集群模块测试](../internal/k8s/dependencies_test.go)禁止依赖 `internal/store` 和 `database/sql`。两者都检查传递依赖。

按用户能单独验收的行为划分 `.scratch/<feature>/`。一次释放后重新放行可以跨调度、存储和界面，一个模块也可以对应多份规格。测试默认放在被测代码旁。Git 不跟踪空目录。

## 3. 文件归属判断

`cmd/platform` 在打开数据库前调用 `internal/config` 解析并校验命令行参数。

| 这张票改变什么 | 首先查看 | 联动检查 |
|---|---|---|
| 默认拓扑或节点容量范围 | `internal/config` | 启动对账、提交校验与非默认拓扑测试。单任务上限在提交时由已存拓扑的最大单节点容量得出 |
| 任务状态与合法操作 | `internal/domain` | 服务的副作用、HTTP 状态码与界面提示 |
| 放置、节点保护、排队原因 | `internal/scheduler` | 独立不变量检查、基准重放。浏览器展示服务返回值 |
| 释放后重调度、并发取消 | `internal/service` | 真实 SQLite 回滚、竞态和重启测试 |
| 数据结构与持久化 | `internal/store/migrations` | 新库、旧库升级、历史查询。handler 不写 SQL |
| 新增 HTTP 字段 | `api/openapi.yaml` | Go 映射和路由测试、生成类型、请求封装及消费组件 |
| 新增页面或 URL | `web/src/pages`、`router.tsx` | 通用布局、正式托管的深链接、前进后退与 404 |
| 任务表格、详情、刷新 | `web/src/features/tasks` | 详情在控制台的抽屉中展示，出现独立 URL 需求时由页面复用同一组件。联动刷新集群资源 |
| 通用控件与工具 | `web/src/components`、`lib` | 出现跨业务复用时提取。通用组件不导入业务特性 |
| Job 规格变化 | `internal/jobmanifest` | 托管清单与独立示例分别核验，派发和 REQ-008 示例共用映射 |
| 集群观测和状态恢复 | `internal/k8s` 读写对象，`internal/service` 判断业务结果 | 模拟客户端和真实集群分别验收 |
| 实验与部署 | `internal/bench` 放方法，`scripts/` 放动作，`deploy/` 放配置 | 可复现的结果精选至 `docs/evidence/`，原始输出留本地 |

前端调用方向为应用入口与路由装配页面，页面组合布局和业务功能，功能调用请求封装及通用组件。`features/` 不回引 `pages/`。两项业务的关联状态优先提升到它们共同的页面。只在有独立 URL 的需求出现时采用 React Router。基准报告先走命令行。

Kubernetes 执行模式由 `cmd/platform` 组装，不单独创建常驻执行器进程。`domain` 定义同步状态以及观测和动作类型，`service` 在锁内判定派发、回写、取消与恢复的结果，`store` 持久化，`internal/k8s` 只通过入口注入的同步接口调用服务。门禁的观测在需要重新列举时退出，平台的 informer 则要重新列举并继续监听。

## 4. 结构怎样演进

| 变更 | 同一 PR 内更新什么 |
|---|---|
| 增加长期模块或重新分配职责 | 更新本页的目录职责、归属表和架构中的依赖边界，移除失效指引 |
| 在同一个包内拆分或重命名文件 | 只改代码和测试 |
| 增加可分享的页面链接 | 更新路由、深链接测试和相关页面说明，README 记录实际可用入口 |
| 难撤销、有取舍且未来难理解的选择 | 增写或替代一条 ADR，标明现行决策 |

当前事实查代码和测试，项目范围查需求基线，模块边界查有效决策与架构，功能行为查已确认的规格及验收项。出现不一致时，先识别欠实现、文档过时或有意迁移。仅影响文件组织的偏差可就地调整，涉及行为或依赖边界的歧义需写清影响再决定。不要为了让测试变绿而改写需求。
