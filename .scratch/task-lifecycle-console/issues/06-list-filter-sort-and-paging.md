# 06: 列表筛选、排序与分页

**What to build:** 用户可以在任务表格上按状态筛选，并在每个筛选按钮上看到该状态的任务数；可以按提交顺序、**申请 GPU 数**或**等待时长**排序；任务很多时分页浏览，每页 20 项。值相同的任务总是按队列先后排列，刷新后不会乱跳。不论在哪种筛选、排序或分页下，同一项任务的**排队原因**都相同。当前页因任务状态变化而变空时，表格自动跳到最后一页。

**Blocked by:** 02: 提交任务与任务表格（AC-01 至 AC-03 的提交与列表部分）

**Status:** resolved

规格：`.scratch/task-lifecycle-console/spec.md`（任务列表、任务视图中的等待时长、布局中的任务表格、刷新与轮询中的空页跳转；验收例 7、8 的排序部分、9 的列表部分、13 的空页跳转；待实测项中的列表接口性能阈值）

- [x] 契约：`GET /api/tasks` 支持以下参数，都可以省略。重新生成前端类型

  | 参数 | 取值 | 默认值 |
  |---|---|---|
  | `page` | 至少为 1 的整数 | 1 |
  | `pageSize` | 1–100 的整数 | 20 |
  | `sort` | `submitted`、`requestedGpus`、`waitSeconds` | `submitted` |
  | `order` | `asc`、`desc` | `desc` |
  | `status` | 四种状态之一，可以重复 | 不筛选 |

- [x] 参数值不合法、`page` 小于 1、`pageSize` 超出 1–100、出现未定义的参数名，都返回 400 `INVALID_ARGUMENT`，`details.field` 为出错的参数名。页码超出最后一页不算错误，返回空的 `items` 和真实的 `total`
- [x] 偏移分页和排序在存储查询中完成：
  - `sort=submitted` 按**提交序号**排序，不按时间戳；提交序号不对外暴露
  - 任何排序下，值相同的任务都按提交序号升序排列
  - 按等待时长排序时，使用本次查询读到的那一次时钟，并且与响应中的 `waitSeconds` 完全一致（完整精度相减后向下取整）
- [x] `total` 为符合筛选条件的任务数；`statusCounts` 统计全部任务，不受筛选影响；全部内容在同一个读事务中读出
- [x] 排队原因不受筛选、排序和分页影响，并且与单独查询详情时相同。可以只为当前页的任务推导原因，不要求先读取整个队列
- [x] 页面：
  - 任务表格上方是单选的状态筛选按钮：全部、排队、运行、已完成、已取消，每个按钮带数量
  - GPU、等待、提交时间三列可以点击排序
  - 分页每页 20 项
  - 当前页为空且 `total > 0` 时，自动跳到最后一页
  - 提交后不改动当前的筛选、排序和页码
- [x] HTTP 测试（真实服务和临时 SQLite，注入确定的 ID 序列和时钟，响应按契约校验）：
  - 需要完成或取消任务来构造前置状态时，复用 04 在 `internal/httpapi/completion_test.go` 中提供的 `changeTask`，通过 HTTP 调用 `complete` 或 `cancel` 并校验响应
  - 验收例 7：提交 25 项各 1 个 GPU 的任务，默认请求返回最新的 20 项且 `total=25`，`page=2` 返回 5 项，`page=3` 返回空的 `items` 且 `total=25`
  - 验收例 7：提交时间相同的 X、Y（Y 的 ID 按字典序在前），`sort=submitted&order=asc` 时 X 在 Y 前；按 `requestedGpus` 排序时，申请数相同的任务按提交序号升序排列
  - 验收例 7：`pageSize=0`、`pageSize=101`、`page=0`、`sort=name`、`status=FAILED`、出现未定义的参数名，都返回 400 `INVALID_ARGUMENT`，`details.field` 为对应的参数名
  - 验收例 7：在 25 项任务的基础上，完成第 1 项、取消最后一项；`status=QUEUED&status=RUNNING` 的 `total=23` 且不含终态任务；`status=COMPLETED` 只返回第 1 项；不论是否筛选，`statusCounts` 都是 `{QUEUED: 17, RUNNING: 6, COMPLETED: 1, CANCELED: 1}`
  - 验收例 8 的排序部分：`sort=waitSeconds&order=desc` 时 C 排在最前；“不足一秒、跨过整秒”用例中，先显式断言 C 的 `submittedAt` 为 10:00:00.9、`admittedAt` 为 10:00:01.1（时钟序列要为启动调度预留读数），再断言 A、B、C 的 `waitSeconds` 都是 0，排序结果为 A、B、C
  - 验收例 9 的列表部分：在 `strict-fifo` 下依次提交 A（4 个）、B（1 个）、D（2 个）、E（1 个），`status=QUEUED&sort=requestedGpus&order=asc&pageSize=1` 时 E 单独在第 1 页，原因仍为 `BLOCKED_BY_HEAD`
- [x] 组件测试（注入模拟的 fetch）：
  - 筛选按钮显示 `statusCounts` 中的数量，点击后请求带上对应的 `status`
  - 点击可排序的列标题，请求带上对应的 `sort` 和 `order`
  - 当前页为空且 `total > 0` 时，表格跳到最后一页
- [x] 待实测项：造一批任务，测量不同任务数下默认列表请求的耗时，记录在本票 Comments 中，供 04 · task-reliability 或 05 · scheduling-benchmark 参考

## Comments

- 来自 05：`useTasks` 通过 `web/src/lib/useFreshQuery.ts` 查询列表，查询键为 `["tasks", ...params]`。把筛选、排序和页码作为 `params` 传入；写后的 `refresh` 会取消 `tasks` 范围内的旧请求，并重新获取当前显示的那一页。不要另写刷新逻辑。
- 来自 05：任务列的单元格是打开详情的按钮，整行点击打开详情，操作列阻止冒泡。加入排序表头和分页时保留这些行为。提交反馈中的“查看”按 ID 打开详情，不依赖新任务在当前页。
- `page` 按正 `int64` 解析，超出整数范围返回 400。有效页码即使大到偏移量可能溢出，也返回空数组和实际总数。仅 `status` 允许重复，同一状态只计一次。
- 切换筛选或排序回到第 1 页。切换到另一排序列时默认降序，再点同一列切换方向。提交任务保留当前视图。
- 默认列表耗时实测，供 `task-reliability` 和 `scheduling-benchmark` 参考。Linux x86_64、Go 1.27.5，启动 `cmd/platform`，使用默认拓扑与策略、临时 SQLite。通过 HTTP 依次提交 T1 到 T10000，每项申请 1 个 GPU。从第 26 项起，每提交一项就完成最早仍在运行的一项。每个测量点均为 6 项运行、19 项排队，其余已完成。
  - 每个测量点暂停写入，复用同一条本机回环 HTTP 连接，串行请求无参数的 `GET /api/tasks`。预热 10 次，采样 100 次。从发起请求计时至读完响应体，不含客户端 JSON 解码。核对每次的总数、各状态计数、20 项页长和首项名称。P95 取耗时升序第 95 个样本。

  | 任务总数 | 中位数（毫秒） | P95（毫秒） |
  |---:|---:|---:|
  | 100 | 0.550 | 0.654 |
  | 1,000 | 0.687 | 0.841 |
  | 10,000 | 2.531 | 2.772 |

  本次只测默认列表的串行读取，未测并发写入或等待时长排序。
- 留给 07：轮询沿用 `useTasks` 当前的筛选、排序和页码，保留已有的空页跳转。组件测试可用 `web/src/testApp.tsx` 的 `queryTaskPage` 构造非默认视图，按请求参数核对轮询前后视图不变。
- 留给 07：切换视图失败时，`useTasks` 保留上次成功的任务页、筛选、排序、页码和更新时间。轮询和“重新加载”继续请求目标视图。标题时间和过时提示使用 `tasks.dataUpdatedAt`，同一视图的后台轮询沿用 `tasks.loading` 控制表格加载状态。
