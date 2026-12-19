# 01: 控制台骨架与系统信息

**What to build:** 用户打开平台首页时，看到单页控制台的骨架。顶栏显示后端连接状态、**执行模式**、队列规则和放置规则。概览、节点占用、提交表单和任务表格几个区块已经按规格的布局顺序排好，暂时只是占位，由后续的票填充。HTTP 层改为接入任务服务和启动配置，后续的票可以直接新增任务和资源路由。

**Blocked by:** None (can start immediately)

**Status:** resolved

规格：`.scratch/task-lifecycle-console/spec.md`（范围与模块、系统信息、布局中的顶栏与区块顺序、依赖；验收例 11 的系统信息部分；待实测项中的 Ant Design 产物体积）

- [x] 准备性重构：HTTP 层的组装方式改为接收任务服务和启动配置（执行模式、队列规则、放置规则），生产入口和测试使用同一种组装方式。现有的健康检查、系统信息、静态资源和错误响应的行为及测试保持不变
- [x] 契约：`GET /api/system` 新增必填字段 `mode`（`sim`、`k8s`）、`queuePolicy`（`runnable-first`、`strict-fifo`）和 `placement`（`best-fit`、`first-fit`），取值与启动参数相同。重新生成前端类型，不手动编辑生成的类型
- [x] 引入 Ant Design。页面从上到下依次为顶栏、概览、节点占用、提交表单、任务表格。顶栏包含平台名称、后端连接状态（沿用现有的 5 秒轮询和失败提示）、执行模式、队列规则和放置规则。不加前端路由
- [x] 窄窗口下各区块按上述顺序堆叠，现有的系统状态显示不出现样式回退
- [x] HTTP 测试（真实服务和临时 SQLite，响应按契约校验）：以 `strict-fifo` 加 `first-fit` 组装时，`/api/system` 返回对应的取值和 `mode=sim`；以默认配置组装时，返回 `runnable-first` 和 `best-fit`
- [x] 组件测试（注入模拟的 fetch）：顶栏显示系统信息返回的模式和两种策略；连接失败时的显示与现有行为一致
- [x] 待实测项：分别记录引入 Ant Design 前后 `vite build` 的产物大小，写入本票 Comments；明显不可接受时停下来报告，不自行替换方案

## Comments

- 待实测项，`vite build` 产物大小（Vite 8.4.4，Ant Design 6.7.4）：

  | 产物 | 引入前 | 引入后 |
  |---|---|---|
  | JS | 260.07 kB（gzip 81.37 kB） | 521.21 kB（gzip 170.26 kB） |
  | CSS | 1.02 kB（gzip 0.56 kB） | 2.55 kB（gzip 0.93 kB） |
  | index.html | 0.47 kB（gzip 0.33 kB） | 0.45 kB（gzip 0.30 kB） |

  引入后 JS 约为原来的两倍，Vite 提示单个产物超过 500 kB。本机托管的单用户控制台可以接受，不更换方案。这只是首次集成的基线，目前只用到 ConfigProvider、中文语言包、Card 和 Empty。02、04、05 加入 Table、Form、Drawer、message 和 Modal 后会继续增大，届时可重新测量，必要时再考虑拆分产物。
- 可运行 `go test -race ./internal/httpapi ./cmd/platform` 复现系统信息的契约测试和启动参数接线检查，运行 `npm --prefix web test` 复现顶栏和区块顺序的组件测试。
- “后端迟迟没有响应”的组件测试曾偶发失败。原因是模拟的 fetch 没有持有 Request，而 Request 只弱引用调用方的 signal；引入 Ant Design 后垃圾回收更频繁，超时的中止会丢失。现在模拟的 fetch 会持有进行中的 Request，与真实的 fetch 一致。后续用永不返回的模拟请求测试超时时，也要这样持有 Request。
- 窄窗口：页面是单列网格，顶栏在 640px 以下换行且不再固定在顶部，启动设置拆成可换行的标签，概览按数据来源分成三加二两行。独立审查发现，平台名称不换行时，在 280px 宽或根字号 20px 的 320–360px 宽窗口下会让整页横向滚动，现已改为在窄窗口下按单词换行。之后在无头 Chrome 中以 375、320、280px 宽和 16、20px 根字号复测，页面宽度都不超过窗口宽度。
- 留给 03：节点占用目前是包在 Card 里的占位。03 应直接替换这个 Card，不要把每个节点的卡片嵌套进去。
- 全部票据完成后复测（2026-12-19，`34cab42`，Vite 8.4.4，Ant Design 6.7.4，`npm --prefix web run build`）：JS 1,060.44 kB（gzip 337.86 kB），CSS 7.33 kB（gzip 2.18 kB），index.html 0.45 kB（gzip 0.30 kB）。JS 约为首次集成后的两倍，Vite 仍提示单个产物超过 500 kB。本机托管的单用户控制台暂不拆分，交付阶段确定静态资源打包方式时再评估。
