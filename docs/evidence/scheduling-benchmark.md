# 离线调度基准证据（REQ-018）

队列规则如何影响平均等待和长时间排队的大任务？固定 Best Fit，比较严格先来、可运行优先，后续加入节点保护。放置规则如何影响资源碎片？固定可运行优先，比较 Best Fit 与 First Fit。两组都看平均等待、最大等待和全部完成用时，数值越小越好。

## 事件与时间

每个到达或完成事件各触发一轮调度。同一时刻先按提交序号处理完成，再按输入顺序处理到达。在线写请求串行执行，交叉测试按上述顺序发起请求。线上并发请求没有完成优先的保证。

从 Unix 纪元起以整数纳秒计时，算例中 1 单位等于 1 秒。每项等待从到达到放行，平均等待的分母为全部任务数，全部完成用时从首次到达（t=0）算到最后一次完成。负载不含取消。

## 人工算例与在线核对

在仓库根目录运行以下命令（本次使用 Go 1.27.5，linux/amd64）。

```sh
go test -race -count=1 ./internal/bench -run '^TestRun(HandCases|RejectsInvalidWorkload)$' -v
go test -race -count=1 ./internal/bench -run '^TestHandCasesMatchOnline$' -v
go test -race -count=1 ./cmd/platform -run '^Test(HelpListsOnlineQueuePolicies|RunRejectsInvalidArgumentsBeforeStartup)$' -v
```

[人工算例测试](../../internal/bench/engine_test.go)在默认拓扑 `node-a:4,node-b:2` 上按[手推时间线](../../internal/bench/testdata/hand_cases.json)核对了 6 组负载、10 行策略结果。每项任务的放行时刻、节点、槽位、完成时刻和每组的三项指标均与手推一致。非法申请量、非正时长和到达乱序均被拒绝。

| 验收例 | 手推结果中的关键差异（时间单位为秒） |
|---|---|
| 1、2 · M5，d=2、d=6 | 两例中，可运行优先都让 T3 提前到 t=2 放行，但 T2 从严格先来的 t=6 推迟到 t=9。 |
| 3 · 碎片 | Best Fit 下 t=5 两节点各空闲 2 个槽位，P4 等到 t=12。First Fit 下 P4 在 t=5 放行。 |
| 4 · 保大节点 | Best Fit 把 Q1 放在小节点，Q2 在 t=1 放行。First Fit 下 Q2 等到 t=10。 |
| 5 · 同时完成 | 可运行优先、Best Fit 下，A 在 t=5 完成后 C 立即占用 node-a 的槽位 0、1。B 随后完成，H 仍要等到 t=15。 |
| 5 · 完成与到达同刻 | 同一策略下，t=5 先完成 A，B 才能在到达时复用 node-b 的槽位 0、1。 |

[交叉测试](../../internal/bench/online_test.go)让每组负载都跑严格先来、可运行优先与 Best Fit、First Fit 的 4 种组合。每次用全新的临时 SQLite 文件和可控时钟启动模拟服务。驱动程序在每个事件前设置时钟，调用提交或完成，通过任务查询读取放行时刻和放置结果。在线完成时刻只由服务报告的放行时刻加任务时长得出。在线重放结束后才运行离线基准。

24 次对照中，84 项任务的放行时刻精确到纳秒，节点和槽位逐项一致，84 次完成操作均返回 `Changed=true`。[启动参数测试](../../cmd/platform/main_test.go)确认 `--queue-policy=node-protection` 在打开数据库前被拒绝，错误提示和 `--help` 中的队列规则都只列出 `runnable-first` 和 `strict-fifo`。

## 待完成

当前只验证了默认拓扑的人工负载，尚不能据此判断策略在随机负载上的表现。按[规格](../../.scratch/scheduling-benchmark/spec.md)逐票更新下表，若提前停止，逐项补记原因、风险和下一步。

| 工单 | 待补证据 |
|---|---|
| [03](../../.scratch/scheduling-benchmark/issues/03-node-protection.md) | 节点保护规则、两组 M5 的预留时间线和验收例 11–13，复核在线行为。 |
| [04](../../.scratch/scheduling-benchmark/issues/04-random-workloads-and-cross-check.md) | 随机负载生成与黄金测试，两种拓扑下种子 1 的前 30 项任务交叉核对。 |
| [05](../../.scratch/scheduling-benchmark/issues/05-report-and-make-target.md) | 提供 `make bench-sched` 和报告复现方式，验证汇总、一致性判定及输出确定性。 |
| [06](../../.scratch/scheduling-benchmark/issues/06-results-and-evidence.md) | 保存原始报告和计时记录，补齐复现环境、精选结果、五个种子的判定、大任务等待、策略取舍和适用边界。 |
