# AI 使用说明

我负责决定平台应该怎么工作、审定规格和最终验收。AI 协助我梳理需求、编写代码和测试、审查改动，也参与编写实验脚本和整理文档。

| 工具 | 模型 | 分工 |
|---|---|---|
| Codex | GPT-6.3 Astra | 默认承担开发任务，独立审查 Claude Code 的实现 |
| Claude Code | Claude Opus 5.5 | 通过访谈澄清需求，起草规格，拆分任务，负责设计类任务的实现，独立审查 Codex 的实现 |
| Antigravity | Gemini Neon | 从使用者的角度审查控制台的界面和操作体验 |

## 从需求到验收

我借鉴了 Matt Pocock 的做法，先通过访谈澄清需求，写成规格，再拆分任务、逐项实现。实现后，我请另一个模型独立审查。以[任务完成后归还 GPU 槽位](../.scratch/task-lifecycle-completion/issues/02-complete-running-task.md)为例，如果同一个完成请求来了两次，平台会不会把已经分给下一项任务的槽位收回去？

1. **澄清需求。** 我让模型先读已有需求和设计，再围绕没有说清的情况追问。我决定哪些操作应改变状态，哪些只需返回当前结果。
2. **写下验收标准。** 模型把决定整理成规格，我逐项审定其中的验收场景。比如，两个模拟节点共有 6 个 GPU 槽位，任务 A、B 分别占满 4 个和 2 个，C 等待 1 个。完成 A 后，C 应自动开始运行，剩余 3 个空闲槽位。再次完成 A，C 仍占用原来的槽位，空闲数仍是 3。
3. **拆分任务并实现。** 模型把规格拆成能单独验证的开发任务，写明依赖和预期结果，再逐项编写代码和测试。比如，归还 A 的槽位和放行 C 必须同时生效，就放在同一个事务里实现，一起测试。[取消任务](../.scratch/task-lifecycle-completion/issues/03-cancel-queued-and-running-tasks.md)则单独实现和验证。
4. **交叉审查和验收。** 我把规格和代码改动交给另一个模型，让它独立检查有没有漏掉的场景或违反约定的实现。对审查意见，我结合代码、测试或实测结果判断是否采纳，修复后再按原来的标准验收。

## 开发中实际遇到的问题

| 问题 | 怎样发现 | 怎样处理 | 证据 |
|---|---|---|---|
| OpenAPI 契约漏掉了两种合法的 `null`。各接口共用的任务视图中，只有运行中的任务才有当前位置 `placement`。排队时取消任务，结束事件中也没有可归还的槽位 `released` | 独立审查时 Redocly 报错，严格校验器拒绝 `null`。两个字段都用 `allOf` 引用了非空的 `Placement`，却没有在 `nullable` 同层声明 `type` | 改用显式声明对象类型的 `NullablePlacement`。新增契约测试，从 `components.schemas` 递归检查可空结构是否声明了类型 | [审查记录](../.scratch/task-lifecycle-console/issues/05-task-detail-drawer-and-linking.md#comments) · [修复提交](https://github.com/zyg2333/mini-ai-computing-platform/commit/83495195105dc83ea01a3e32f208152de0c36df0) |
| 状态筛选测试每次都在整张任务表里找按钮，反复计算无关按钮的可访问名称 | [`965f414`](https://github.com/zyg2333/mini-ai-computing-platform/commit/965f4147c16bdc061b4dd8563292559147c3e506) 合入后，持续集成（CI）中该测试偶尔超过 5 秒，本地单核并发运行也能复现 | 把查询范围缩到“按状态筛选”按钮组，保留原断言和超时限制。相同单核条件下连续三次通过 | [PR #4 的修复与复测](https://github.com/zyg2333/mini-ai-computing-platform/pull/4) |
| 前端测试环境 jsdom 计算按钮图标字号时，沿父元素逐层反复解析 `inherit` | [`679b94c`](https://github.com/zyg2333/mini-ai-computing-platform/commit/679b94c55469f232203a032e7a0732143c8cf281) 只改了文档，CI 却再次在按角色查找按钮时超时 | 仅在测试主题中把图标字号改为等效的 `1em`，保留可访问性检查和超时限制 | [修复提交 `b9a5587`](https://github.com/zyg2333/mini-ai-computing-platform/commit/b9a55870f5277284354cb377287c8404dc304171) |
| 验证 Kubernetes 删除保护时，脚本的 30 秒定时器到期，却无法证明 Job 已保留满 30 秒 | 在本地 kind 集群实测时，两次采样时间只相差 29.230 秒，核对程序拒绝了这轮结果 | 脚本改为核对实际采样间隔，不足时补等。复测记录到 30.001 秒 | [实验与修复记录](../.scratch/k8s-design/issues/04-kind-ttl-and-finalizer.md#comments) |
| Claude Code 写的测试核对节点列表时只看数量，误以为去掉 GPU 标签后节点仍应留在列表中 | Codex 对照接口契约和 [kind 自测](../.scratch/k8s-dispatch/issues/02-k8s-startup-and-cluster-view.md#comments)，发现模拟客户端（fake clientset）的 Watch 没有按标签过滤更新。集群中去掉标签后，节点在 1 秒内从列表消失 | 改为按节点名断言，先确认测试失败，再让容量计算跳过没有标签的节点 | [审查记录](../.scratch/k8s-dispatch/issues/02-k8s-startup-and-cluster-view.md#外部审查与修复) · [修复 `dfee4d6`](https://github.com/zyg2333/mini-ai-computing-platform/commit/dfee4d65406c2b8c267cd4fbab3caddb308af46b) |
| Claude Code 的交接记录称，拓扑为空时提交任务会提示申请量超过上限（0 个 GPU） | Codex 核对提交逻辑，发现 `MAX(capacity)` 返回 `NULL`，读入整数时失败，接口实际返回 HTTP 500 `INTERNAL` | 先更正交接记录。随后让 Kubernetes 模式按最近观测到的最大单节点可分配量设置上限，为 0 时不因超限拒绝提交 | [更正记录 `c2ffa72`](https://github.com/zyg2333/mini-ai-computing-platform/commit/c2ffa724775be04e5c9f8da8c53ed921708d2a0d) · [代码修复 `0ae2b96`](https://github.com/zyg2333/mini-ai-computing-platform/commit/0ae2b96ae3110252f7c7244eaa7f3b6a1392de73)<br>该场景无集群实测 |
| Codex 写的证据核对器漏查了取消重试后是否重复归还额度 | Claude Code 在 [kind 实测记录的副本](../.scratch/k8s-dispatch/issues/07-kind-evidence-and-k8s-mode-release.md#独立审查复核)中给重试后的任务详情追加第二条 `CANCELED` 事件，旧核对器仍然通过 | 重试后立即查询详情，逐份核对结束事件是否唯一、归还轮次和额度是否正确、结束时间是否不变。新核对器拒绝了这份副本 | [修复 `84a2a13`](https://github.com/zyg2333/mini-ai-computing-platform/commit/84a2a1396d312ae1478d38a3877ff59e51790991) · [kind 复跑](https://github.com/zyg2333/mini-ai-computing-platform/commit/b04051054d324e67acab10e8a05fd5d32b3b201b)确认只归还一次 |
| 替代 Pod 已成功，任务也已完成，Codex 实现的任务详情仍显示旧节点和 `Pending` 状态 | Claude Code 用 fake clientset 和 SQLite 复现。两个 Pod 在同一秒创建时，旧 Pod 可能排在成功的 Pod 前面 | 已完成的任务优先显示同一 Job UID 下的成功 Pod。即使它离开缓存，也保留已存的成功快照 | [复现记录](../.scratch/k8s-dispatch/issues/05-result-writeback.md#外部审查与复核) · [修复 `34550e4`](https://github.com/zyg2333/mini-ai-computing-platform/commit/34550e4f052d2f0ef1f12034550664e2415128c7)<br>该场景无集群实测 |
| 控制台的状态标签难以辨认，刷新失败时整块变淡，文字更难读。<br>实现者（早期阶段，无法归因到工具） | [Claude Code 的审计代理](https://github.com/zyg2333/mini-ai-computing-platform/commit/c886ef9a98a537efb3c6115e616465c7b6edf3bc)发现，排队、运行、取消中和失败四种标签的文字对比度只有 1.83:1 到 3.66:1 | 为六种状态分别设置文字和背景色。刷新失败时保留原有对比度，用左侧色条和“已过时”标记提示用户 | [配色验收记录](../.scratch/final-delivery/issues/01-console-contrast-aa.md#合入与关闭) · [合入修复 `e588e0b`](https://github.com/zyg2333/mini-ai-computing-platform/commit/e588e0b85cb6efd3bb34b6fc6eed7e9061f4b3f5) |

我从 Kubernetes [派发、回写与取消](../.scratch/k8s-dispatch/issues/)和[重启对账](../.scratch/k8s-reconcile/issues/)两个阶段的 **115 条未去重的问题记录**中选了表中的 4 个交叉审查案例。配色问题单列，不计入统计。交叉审查发现 51 条（Claude Code 发现 Codex 实现中的 43 条，Codex 发现 Claude Code 实现中的 8 条），自查发现 64 条。约三分之一是维护性问题。除 [1 条未采纳](../.scratch/k8s-dispatch/issues/02-k8s-startup-and-cluster-view.md#外部审查与修复)外，其余都有对应修改。

## 人为植入的缺陷

为了检查测试能否发现错误，我在隔离的临时工作树里逐一植入四种改动。这些是人为设计的实验，不计入 AI 开发中实际遇到的问题。

测试检出了取消后跳过重调度、重复释放 GPU 槽位，以及删掉写锁后把读取状态移到写事务之前这三种改动。只删进程内写锁时，完整测试和追加的 20 轮并发测试都没有报错。当前 SQLite 只有一个连接，写事务先取得数据库写锁再读状态，仍能把写操作串行化。换成多连接后需要重新验证。详见[任务可靠性验证证据](evidence/task-reliability.md#植入缺陷实测)。

## 如何核验核心功能

| 核验方式 | 检查内容 |
|---|---|
| 自动化测试 | `make check` 包含单元测试、服务与存储集成测试、HTTP 接口与契约测试、前端组件测试。服务层测试和离线算例共同验证调度规则。例如，服务层测试会检查重复完成 A 后任务状态、槽位归属和事件记录是否保持不变。 |
| 浏览器测试 | `make e2e` 用 Chromium 在实际运行的平台上提交任务、观察排队、完成 A 并确认 C 自动运行，还检查申请 0 个 GPU 时的提示。重复完成由服务和接口测试覆盖。 |
| 离线基准 | `make bench-sched` 用相同负载比较不同调度策略的平均等待、最大等待和全部完成用时，核对默认策略的取舍。 |
| 集群实测 | 在本地 kind 集群用模拟 GPU 验证 Job 的截止时间、终止宽限和删除保护，再以 Kubernetes 模式启动平台，验证派发、结果回写、取消、重启对账和外部删除后的取消恢复。真实 GPU 分配未验证。 |
| 人工验收 | 按[操作走查](guide.md#操作走查)核对页面与资源变化，另行检查[非默认节点容量下的输入提示和窄屏详情面板](../.scratch/task-lifecycle-console/issues/08-e2e-main-path-and-ci.md#comments)。 |

各项需求对应的测试位置、复现命令和验证限制见[验证对照表](verification.md)。

## 记录的局限

从项目搭建到 Kubernetes 设计，早期记录只能区分实现者、审查者等角色。从 Kubernetes 派发阶段起，工单 Comments 开始标注“实现者”和“发现者”。对本次统计的“派发、回写与取消”和“重启对账”两个阶段，我根据这些标注逐条归因到具体工具。仅在这两个阶段，工单只写“用户转交的独立审查”、未注明工具的，统一按 Claude Code 归因。

只统计同时标注实现者和发现者的问题，不计标为“提出者”或“建议者”的建议。同一问题在不同审查维度各记一条时分别计数。问题由人工分类，对话中当场否决的建议也没有系统留存，不能据此比较各模型的出错率。
