# 04: 完成与取消（AC-04 至 AC-06 的 API 与页面）

**What to build:** 用户可以在任务表格中**完成**运行中的任务，**取消**排队中或运行中的任务。完成 A 之后，表格和节点占用随即刷新，用户看到 C 无需重新提交就在 node-a 运行。重复操作得到中性的“无变化”提示；状态冲突时，用户看到任务当前的状态；任务不存在时，用户看到明确的错误。请求结果未知时，用户可以安全地重试同一操作。API 调用方从响应中读到 `changed` 和操作后的任务视图，并能按错误码区分状态冲突和任务不存在。

**Blocked by:** 02: 提交任务与任务表格（AC-01 至 AC-03 的提交与列表部分）；03: 节点占用视图与变化高亮

**Status:** resolved

规格：`.scratch/task-lifecycle-console/spec.md`（端点、完成与取消的响应、错误码、完成与取消、结果与错误的显示、刷新与轮询的刷新范围表、结果未知；验收例 1 的完成部分、2、3 中完成和取消的 404 部分、5、6 的 H 部分、8 的取消部分，以及 13 中与完成、取消相关的各项）

- [x] 契约：
  - `POST /api/tasks/{id}/complete` 和 `POST /api/tasks/{id}/cancel`：不接收请求体，带了也忽略；已改变和无变化都返回 200 和 `{changed, task}`
  - `ErrorCode` 新增 `TASK_NOT_FOUND`（404，无 `details`）和 `STATE_CONFLICT`（409，`details` 为 `{taskId, status, operation}`，`operation` 为 `complete` 或 `cancel`），按 02 建立的方式定义各自的 `details` 结构
  - 重新生成前端类型
- [x] 错误映射：服务层的“任务不存在”映射为 `TASK_NOT_FOUND`，与路由级的 `NOT_FOUND` 分开；“状态冲突”映射为 `STATE_CONFLICT`；内部错误返回 `INTERNAL`
- [x] 调整现有契约测试的辅助逻辑：它目前把所有 404 都当作“没有匹配到操作”的路由错误。改为路由级的 `NOT_FOUND` 仍按路由错误的响应定义校验，`TASK_NOT_FOUND` 按匹配到的操作所声明的 404 响应校验
- [x] 完成和取消的响应中，`waitSeconds` 按已保存的放行时间或结束时间计算，重复操作也一样
- [x] 页面操作：
  - 只有 RUNNING 的行显示“完成”，QUEUED 和 RUNNING 的行显示“取消”，终态行没有操作
  - “取消”需要确认一次，“完成”不需要确认
  - 请求进行中，该行对应的按钮禁用
- [x] 结果显示，由前端按 `code` 分支，文字使用服务端的 `message`，映射集中在一个模块：
  - `changed=true` 显示成功提示；`changed=false` 显示中性提示，例如“A 已是 COMPLETED，无变化”
  - `STATE_CONFLICT` 和 `TASK_NOT_FOUND` 显示错误提示
  - 返回 `INTERNAL`、连接失败或超时时，提示“操作结果未知”并提供“重试”，重试时重发同一操作，页面按重试的实际响应显示
- [x] 刷新范围：成功、无变化、`STATE_CONFLICT`、`TASK_NOT_FOUND` 和结果未知之后，都重新获取列表和节点占用（打开着的详情由 05 加入）。表格和节点占用以查询结果为准，不用操作响应改写缓存
- [x] HTTP 测试（真实服务和临时 SQLite，注入确定的 ID 序列，响应按契约校验）：
  - 验收例 1 的完成部分：完成 A 返回 200、`changed=true`，A 为 COMPLETED，有 `endedAt`，`placement` 为 `null`；此后列表中 C 为 RUNNING，在 node-a 槽位 0；B 不变；`totalFree` 为 3
  - 验收例 2：再完成 A 返回 `changed=false`，`totalFree` 仍为 3；取消 C 返回 `changed=true`，`totalFree` 为 4；再取消 C 返回 `changed=false`，`totalFree` 仍为 4；B 始终为 RUNNING
  - 验收例 3 的 404 部分：A 的 ID 注入含 a–f 的规范 UUID v4，对不存在的规范 ID、A 的 ID 的大写形式和 32 位无连字符形式分别执行完成和取消，都返回 404 `TASK_NOT_FOUND`，状态不变
  - 验收例 5 的 H 部分：完成排队中的 C 返回 409 `STATE_CONFLICT`，`details` 为 `{taskId: C, status: QUEUED, operation: complete}`；任务列表和节点占用不变
  - 验收例 6 的 H 部分（资源碎片）：从空库依次提交 T1、T2、T3（各 2 个），完成 T1、T2，再提交 X（4 个）。X 为 QUEUED，`queueReason` 为 `{FRAGMENTED, 4, 2}`
  - 验收例 8 的取消部分（等待时长），注入每次读取前进 1 秒的时钟，分两个场景：
    - 从排队中取消：依次提交 A（4 个）、B（2 个）、C（1 个），C 排队；取消 C 的响应中 `waitSeconds` 等于结束时间减提交时间；再取消一次，响应中的值不变；之后查询列表，值也不变（详情接口在 05 才有）
    - 运行中取消：在验收例 1 中完成 A、C 放行之后取消 C，响应中 `waitSeconds` 等于放行时间减提交时间；之后的查询中值不变
- [x] 组件测试（注入模拟的 fetch）：
  - 页面显示 C 为 RUNNING，点击“完成”后模拟返回 409，`status` 为 CANCELED：显示服务端的提示文字，并重新请求列表和节点占用
  - `changed=false` 显示中性提示，不使用成功或错误样式
  - 点击“取消”先出现确认；确认后恰好发出一次取消请求，放弃确认则不发请求
  - QUEUED 行没有“完成”按钮；终态行没有操作按钮
  - 完成请求连接失败或返回 500 `INTERNAL`：出现“重试”，不出现“未做任何更改”；推进定时器后完成请求仍然只发出过一次，只有用户点击“重试”才发出第二次（写操作不自动重试）
  - 刷新范围：`changed=false`、409、404 之后，重新请求列表和节点占用

## Comments

- 来自 03：`web/src/Console.tsx` 传给提交表单的刷新回调会同时刷新列表和节点占用。完成和取消的刷新范围与提交相同，应把它提取为一个函数共用，不要另写一个只刷新列表的回调。
- 运行 `go test -race ./internal/httpapi` 验证完成与取消的契约、重新放行、重复操作、状态冲突、任务不存在、资源碎片和等待时长。运行 `npm --prefix web test -- src/TaskActions.test.tsx` 验证行操作、取消确认、反馈、手动重试和刷新范围。
- 已落实 03 的刷新要求。提交、完成和取消共用 `web/src/Console.tsx` 的 `refreshAfterWrite`，05 可在这里加入打开着的详情。
