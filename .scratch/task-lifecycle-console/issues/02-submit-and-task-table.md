# 02: 提交任务与任务表格（AC-01 至 AC-03 的提交与列表部分）

**What to build:** 用户在页面上填写名称和**申请 GPU 数**后提交任务。被立即**放行**时，看到任务放到了哪个**节点**的哪些**槽位**；进入排队时，看到一条带**排队原因**的提示，而不是错误。请求不合法或超出上限时，错误显示在对应字段下方，并保留输入。提交的任务出现在任务表格中，默认最新的在最前，概览中显示运行和排队的任务数。API 调用方可以按稳定的错误码区分请求不合法和超出上限，任务视图中带有服务端计算的**等待时长**。

**Blocked by:** 01: 控制台骨架与系统信息

**Status:** resolved

规格：`.scratch/task-lifecycle-console/spec.md`（提交请求、任务视图、任务列表的响应结构、错误码、布局中的提交表单与任务表格、显示规则、提交表单、结果与错误的显示中与提交相关的行、刷新与轮询的刷新范围表、结果未知中的提交部分；验收例 1 的提交部分、3 的申请 0 个、4、6 的 C 部分、8 中除排序以外的部分、13 中与提交相关的各项）

- [x] 契约：
  - `POST /api/tasks`：请求体只允许 `name` 和 `requestedGpus`，两者必填，`additionalProperties: false`；成功返回 201 和任务视图
  - `GET /api/tasks`：返回 `{items, total, page, pageSize, statusCounts}`，本票只支持默认值（第 1 页、每页 20 项、按提交顺序倒序、不筛选）。查询参数、参数校验和分页在 06 实现
  - 任务视图的字段全部 required，不适用时为 `null`：`id`、`name`、`requestedGpus`、`status`、`submittedAt`、`admittedAt`、`endedAt`、`placement {nodeName, slots}`、`queueReason {kind, totalFree, maxNodeFree}`、`waitSeconds`
  - `ErrorCode` 新增 `INVALID_ARGUMENT` 和 `GPU_REQUEST_EXCEEDS_LIMIT`。每个错误码定义各自的 `details` 结构并标明必填字段，在对应操作的响应中引用，使契约测试能发现缺少 `field` 或 `limit` 的错误响应。后续的票按同样的方式扩展其他错误码
- [x] 错误映射：
  - 服务层的“请求不合法”映射为 400 `INVALID_ARGUMENT`，`details` 为 `{field, reason}`，`field` 使用 API 中的名称，例如服务层的 `requestedGPUs` 映射为 `requestedGpus`
  - HTTP 层的解析错误也返回 `INVALID_ARGUMENT`：未定义的字段用它自己的名称（例如 `runSeconds`），类型不符用对应字段名，JSON 格式错误或请求体不是对象时 `field` 为 `null`
  - 服务层的“超出上限”映射为 400 `GPU_REQUEST_EXCEEDS_LIMIT`，`details` 为 `{limit}`
  - 内部错误返回 `INTERNAL`，原始错误只写服务端日志
- [x] 等待时长按词表计算，用完整精度的时间戳相减后向下取整，最小为 0：
  - 查询时每次请求只读一次时钟，同一个响应中所有排队任务按这一时刻计算
  - 提交的响应沿用本次提交读到的那一次时钟，不另读时钟，因此立即排队的任务 `waitSeconds` 为 0
- [x] `statusCounts` 包含四种状态的全部任务计数，没有任务的状态为 0。列表的全部内容在同一个读事务中读出
- [x] 提交表单：
  - 不做拦截式校验，所有提交都发给服务端
  - 名称框旁边按 Unicode 码点显示计数（如 `12/64`），不使用 `maxLength`
  - 请求进行中时，提交按钮禁用，按回车也不再发请求；请求结束后恢复
  - 201 RUNNING 显示成功提示，例如“已放行 train-v1 到 node-a 槽位 0–3”；201 QUEUED 用提示性样式，例如“已排队：总量不足，全局空闲 0 个”。“查看”链接由 05 加入
  - `INVALID_ARGUMENT` 的 `field` 对应输入框时显示在该输入框下方，否则显示在表单级别；`GPU_REQUEST_EXCEEDS_LIMIT` 显示在 GPU 字段下方并带上限；两种情况都保留输入，并且之后不发出任何查询请求
  - 写操作返回 `INTERNAL`、连接失败或超时时，按“提交结果未知”处理：保留输入，提示“提交结果未知，请先查看任务列表”，重新获取列表，不提供“重试提交”，也不出现“未做任何更改”
- [x] 任务表格：列为任务（名称 · ID 前 8 位）、GPU、状态、位置或排队原因、等待、提交时间、操作（操作列由 04 填充）。槽位按规格的显示规则写成范围或逐个列出；排队原因由前端按结构化字段生成文字；等待时长按秒、分、时格式化；时间按浏览器本地时区显示
- [x] 概览显示运行数和排队数，数据来自 `statusCounts`。提交成功后列表重新获取；默认视图下新任务位于第 1 页第一行
- [x] HTTP 测试（真实服务和临时 SQLite，注入确定的 ID 序列和时钟，每个响应按契约校验）：
  - 验收例 1 的提交部分：依次提交 A（4 个）、B（2 个）、C（1 个）。A 为 RUNNING，`placement` 为 node-a 槽位 0–3；B 为 node-b 槽位 0–1；C 为 QUEUED，`queueReason` 为 `{INSUFFICIENT_TOTAL, 0, null}`，`placement` 为 `null`
  - 验收例 3：申请 0 个返回 400 `INVALID_ARGUMENT`，`details.field` 为 `requestedGpus`，任务总数不变
  - 验收例 4：带 `runSeconds`、`requestedGpus` 为 `"4"` 或 `4.5`、JSON 格式错误、缺少 `name`，都返回 400 `INVALID_ARGUMENT`，`details.field` 依次为 `runSeconds`、`requestedGpus`、`requestedGpus`、`null`、`name`；申请 5 个返回 `GPU_REQUEST_EXCEEDS_LIMIT`，`limit` 为 4；未定义的 API 路径仍返回 404 `NOT_FOUND`。每个被拒绝的请求都不改变任务列表
  - 验收例 8 中除排序以外的部分：注入每次读取前进 1 秒的时钟，A、B 的 `waitSeconds` 为 0，C 的 `waitSeconds` 等于查询时刻减提交时间；提交 C 的 201 响应中 `waitSeconds` 为 0。“不足一秒、跨过整秒”用例在本票只断言 `waitSeconds` 的值，排序部分在 06 断言（该用例需要“完成”，可以在测试中通过服务层构造前置状态）。启动调度也会读一次时钟，时钟序列要为它预留读数；先显式断言 C 的 `submittedAt` 为 10:00:00.9、`admittedAt` 为 10:00:01.1，再断言三项任务的 `waitSeconds` 都是 0
  - 默认列表按提交顺序倒序，`total` 和 `statusCounts` 正确
- [x] 组件测试（注入模拟的 fetch）：
  - 201 RUNNING 和 201 QUEUED 的反馈文字与样式不同，QUEUED 不使用错误样式
  - 验收例 6 的 C 部分：任务的 `queueReason` 为 `{FRAGMENTED, 4, 2}` 时，任务行显示“资源碎片，全局空闲 4 个，单节点最多空闲 2 个”
  - `INVALID_ARGUMENT` 按 `field` 显示在输入框下方；`field` 为 `null` 或 `runSeconds` 时显示在表单级别
  - `GPU_REQUEST_EXCEEDS_LIMIT`（`limit` 为 4）在 GPU 字段下方显示上限 4，输入框保留原值
  - 提交请求尚未返回时再点“提交”或按回车，只发出一次 `POST /api/tasks`；请求结束后可以再次提交
  - 提交连接失败或返回 500 `INTERNAL`：保留输入，提示结果未知，没有“重试提交”，不出现“未做任何更改”；之后推进定时器，`POST /api/tasks` 仍然只发出过一次（写操作不自动重试）
  - 名称输入 64 个汉字时计数为 `64/64`，输入 emoji 时按码点计数

## Comments

- 运行 `go test -race ./internal/httpapi` 验证提交、默认列表、错误响应和等待时长。运行 `npm --prefix web test -- src/Tasks.test.tsx` 验证表单、反馈、刷新范围、概览和任务表格。
- 在空库和默认拓扑下，依次提交 A（4 个）、B（2 个）、C（1 个）。表格从上到下为 C、B、A，概览显示运行 2、排队 1。再提交申请 0 个的任务，GPU 字段下方应显示错误，列表不变。
