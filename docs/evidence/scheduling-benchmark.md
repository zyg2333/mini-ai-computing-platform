# 离线调度基准证据（REQ-018）

队列规则如何影响平均等待和长时间排队的大任务？固定 Best Fit，比较严格先来、可运行优先和节点保护。放置规则如何影响资源碎片？固定可运行优先，比较 Best Fit 与 First Fit。两组都看平均等待、最大等待和全部完成用时，数值越小越好。

## 事件与时间

每个到达或完成事件各触发一轮调度。同一时刻先按提交序号处理完成，再按输入顺序处理到达。在线写请求串行执行，交叉测试按上述顺序发起请求。线上并发请求没有完成优先的保证。

从 Unix 纪元起以整数纳秒计时，算例中 1 单位等于 1 秒。每项等待从到达到放行，平均等待的分母为全部任务数，全部完成用时从首次到达（t=0）算到最后一次完成。负载不含取消。

## 人工算例与在线核对

在仓库根目录运行以下命令（本次使用 Go 1.27.5，linux/amd64）。

```sh
go test -race -count=1 ./internal/bench -run '^TestRun(HandCases|RejectsInvalidWorkload|RejectsInvalidSetup|ReservesAtNanosecondThresholdAndRechecksNextRound)$' -v
go test -race -count=1 ./internal/bench -run '^TestHandCasesMatchOnline$' -v
go test -race -count=1 ./cmd/platform -run '^Test(HelpListsOnlineQueuePolicies|RunRejectsInvalidArgumentsBeforeStartup)$' -v
```

[人工算例测试](../../internal/bench/engine_test.go)按[手推时间线](../../internal/bench/testdata/hand_cases.json)核对了 9 组负载、15 行策略结果。每项任务的放行时刻、节点、槽位、完成时刻，以及每轮的预留变化和每组的三项指标均与手推一致。除例 11、12 外，拓扑均为 `node-a:4,node-b:2`。非法申请量、非正时长、到达乱序和节点保护搭配 First Fit 均被拒绝。

| 验收例 | 手推结果中的关键差异（时间单位为秒） |
|---|---|
| 1、2 · M5，d=2、d=6 | 两例中，可运行优先都让 T3 提前到 t=2 放行，但 T2 从严格先来的 t=6 推迟到 t=9。 |
| 3 · 碎片 | Best Fit 下 t=5 两节点各空闲 2 个槽位，P4 等到 t=12。First Fit 下 P4 在 t=5 放行。 |
| 4 · 保大节点 | Best Fit 把 Q1 放在小节点，Q2 在 t=1 放行。First Fit 下 Q2 等到 t=10。 |
| 5 · 同时完成 | 可运行优先、Best Fit 下，A 在 t=5 完成后 C 立即占用 node-a 的槽位 0、1。B 随后完成，H 仍要等到 t=15。 |
| 5 · 完成与到达同刻 | 同一策略下，t=5 先完成 A，B 才能在到达时复用 node-b 的槽位 0、1。 |

### 节点保护

节点保护（`node-protection`）只在离线基准中与 Best Fit 搭配。每轮开始时，若没有预留，提交序号最小的排队任务已等待至少 T 且仍放不下，就在容量足够的节点中选空闲量最多者。空闲量相同取容量最小者，再平局取节点名字节序最靠前者。阈值按整数纳秒判断，达到阈值本身不触发调度。

同一时刻最多预留一个节点。预留期间，已运行的任务照常完成，后续任务按可运行优先使用其他节点。预留不随空闲量变化而迁移。队头在全部节点中按 Best Fit 放置，放行时立即解除预留，同轮后续任务就能使用原预留节点。到下一轮才判断是否保护新队头。

下表记录引擎返回的预留区间和指标，时间单位为秒。例 11–13 只用于测试。

| 验收例 | T | 预留节点 | 设立 → 解除 | 关键放行结果 | 平均等待 / 最大等待 / 全部完成 |
|---|---:|---|---|---|---|
| 1 · M5，d=2 | 0 | node-a | 1 → 6 | T4 在 t=4 使用 node-b 的槽位 0，T2 在 t=6 独占 node-a。 | 1.5 / 5 / 10 |
| 2 · M5，d=6 | 0 | node-a | 1 → 6 | T2 仍在 t=6 放行，T4 等到 t=8 才能使用 node-b 的槽位 0。 | 2.5 / 5 / 14 |
| 11 · 8+8+4+2 | 20 | node-a | 21 → 25 | H 在 t=21 恰好等待 20 秒。t=25 时 H 占用 node-b 的槽位 0–7，D 同轮取得 node-a 的槽位 5–7。 | 5.6 / 24 / 40 |
| 12 · 4+4 | 0 | node-a | 1 → 10 | t=4 时 node-b 空闲更多，预留不变。S 在 t=5 使用 node-b 的槽位 0，H 在 t=10 独占 node-a。 | 1.8 / 9 / 20 |
| 13 · 空闲量相同 | 0 | node-b | 1 → 5 | 两节点各空闲 1 个槽位，选容量较小的 node-b。S 在 t=2 使用 node-a 的槽位 3，H 在 t=5 独占 node-b。 | 1 / 4 / 10 |

另用相隔 1 ns 的完成事件核对阈值边界。第一项预留在等待恰好达到 T 时设立，队头放行后，下一轮才为新队头设立第二项预留。

### 在线核对

[交叉测试](../../internal/bench/online_test.go)让验收例 1–5 的 6 组负载各跑严格先来、可运行优先与 Best Fit、First Fit 的 4 种组合。每次用全新的临时 SQLite 文件和可控时钟启动模拟服务。驱动程序在每个事件前设置时钟，调用提交或完成，通过任务查询读取放行时刻和放置结果。在线完成时刻只由服务报告的放行时刻加任务时长得出。在线重放结束后才运行离线基准。

24 次对照中，84 项任务的放行时刻精确到纳秒，节点和槽位逐项一致，84 次完成操作均返回 `Changed=true`。[启动参数测试](../../cmd/platform/main_test.go)确认 `--queue-policy=node-protection` 在打开数据库前被拒绝，错误提示和 `--help` 中的队列规则都只列出 `runnable-first` 和 `strict-fifo`。

## 随机负载与在线核对

[生成器](../../internal/bench/random.go)对每种拓扑分别使用种子 1–5，每批固定 200 项。调用 `bench.RandomWorkload(topology, seed)` 可重建一批任务，比较策略时让所有策略共用这批输入。

最大节点容量记为 Cmax。每项有 30% 的概率为大任务，申请 Cmax 个 GPU。其余 70% 为小任务，申请量在 1 到 ⌊Cmax / 2⌋ 之间按整数均匀抽取。时长服从均值为 10 秒的指数分布。首项在 t=0 到达，后续到达间隔服从均值为 1/λ 秒的指数分布。按负载强度 ρ=0.8 计算 λ = 0.8 × GPU 总数 ÷（平均申请量 × 10），计算时保留完整精度。

| 拓扑 | 小任务申请量 | 平均申请量 | λ（项/秒，近似值） |
|---|---|---:|---:|
| `node-a:4,node-b:2` | 1、2 | 2.25 | 0.2133 |
| `node-a:8,node-b:8,node-c:4,node-d:2` | 1、2、3、4 | 4.15 | 0.4241 |

每批用 Go 的 `math/rand/v2` 和 `rand.NewPCG(seed, 0)` 建一个独立随机流。逐项依次抽取到达间隔（首项跳过）、大小类别（`Float64() < 0.3` 为大任务）、小任务申请量（仅小任务调用 `1 + IntN(Cmax / 2)`）、时长。用 `float64` 累加到达间隔，每项生成后将绝对到达时刻和时长分别四舍五入到整数纳秒，时长至少 1 ns。

在仓库根目录用 Go 1.27.5（linux/amd64）复现随机测试。

```sh
go test -race -count=1 ./internal/bench -run '^TestRandomWorkload' -v
```

[生成器测试](../../internal/bench/random_test.go)核对了 10 批负载的可复现性。黄金测试固定 4+2 拓扑、种子 1，逐项核对前 5 项，再按输入顺序对 200 行 `到达纳秒,申请GPU数,时长纳秒`（十进制，行尾 LF）计算 SHA-256。升级 Go 后若测试失败，先核查随机流和采样规则。修改生成规则时同步更新黄金值和报告，并在提交说明中写明原因。

[随机交叉测试](../../internal/bench/online_test.go)取两种拓扑下种子 1 的前 30 项，分别运行与人工负载相同的 4 种在线组合。8 次对照共 240 项任务，放行时刻精确到纳秒，节点和槽位逐项一致，240 次完成均返回 `Changed=true`。

## 待完成

已核对人工负载与随机负载的放行决定。比较策略表现还需运行五个种子的完整实验。按[规格](../../.scratch/scheduling-benchmark/spec.md)逐票更新下表，若提前停止，逐项补记原因、风险和下一步。

| 工单 | 待补证据 |
|---|---|
| [05](../../.scratch/scheduling-benchmark/issues/05-report-and-make-target.md) | 提供 `make bench-sched` 和报告复现方式，验证汇总、一致性判定及输出确定性。 |
| [06](../../.scratch/scheduling-benchmark/issues/06-results-and-evidence.md) | 保存原始报告和计时记录，补齐复现环境、精选结果、五个种子的判定、大任务等待、策略取舍和适用边界。 |
