# 01: 门禁迁移与依赖方向测试

**What to build:** 平台开发者能在 `internal/k8s` 中找到门禁原型的创建或认领、删除保护移除、观测和只读分类对账代码，后续票据在此基础上接入平台。门禁入口 `cmd/k8s-gate` 保留，改为调用 `internal/k8s` 和映射公开的身份构造，门禁条件 3–5 的证据仍可复跑。架构的依赖约束第一次有了机械检查：调度器只依赖领域类型，集群模块不依赖存储和 SQL。平台行为完全不变。

**Blocked by:** None (can start immediately)

**Status:** resolved

规格：`.scratch/k8s-dispatch/spec.md`（门禁迁移、依赖方向测试、交付顺序 1、文档同步中的票 01；验收例 15、16；用户故事 62–65、68、69）

- [x] 门禁代码按“门禁迁移”一节迁入 `internal/k8s`，门禁入口改为调用它。门禁只复用映射公开的身份构造，注入托管者 `mini-ai-gate`；门禁的实验 Job（带托管者标签、不带 `result-sync`）仍由门禁自己构造，名称前缀不做参数化
- [x] 门禁已定语义保持不变：空列表一律为 Unknown；归属不符且正在删除时按删除优先报告 Terminating；Pod 进入终态即视为资源已释放。门禁观测忽略首次列举的通知、需要重新列举时退出的行为原样保留，平台以后不复用它
- [x] 删除门禁内的映射一致性测试；门禁其余测试迁移后仍然通过。门禁身份改用映射的身份构造后，输入收紧为规范小写 UUID v4 和正整数轮次：测试数据中的 `42`、轮次 0 等改为合法值，保留 63 字符名称长度的边界测试；门禁 CLI 的 `claim`、`release-hold` 等子命令也按同一范围校验，并在 Comments 说明这一收紧
- [x] 门禁的 kind 脚本中硬编码的测试包路径、`-run` 测试名和源码摘要范围同步调整到迁移后的位置，确保脚本确实运行了目标测试（例如断言测试输出中出现目标测试名），不会因为“没有可运行的测试”而成功退出
- [x] 依赖方向测试放在被测代码旁，用 `go list -deps` 断言：`internal/scheduler` 的非标准库依赖只有 `internal/domain`，且不含 `database/sql`、`net/http`；`internal/k8s` 不依赖 `internal/store` 和 `database/sql`。随 `make check` 运行，CI 配置不变
- [x] 复跑门禁条件 3–5 的实测或离线核对，结果追加到本票 Comments（命令、环境、观察、未验证项）
- [x] 目录规划 §2 把“架构检查脚本”改为依赖方向测试的实际位置；本地章程 M0 同步
- [x] 平台行为不变：`make check`、`make smoke`、`make e2e` 通过；`--mode=k8s` 仍拒绝启动
- [x] README 中 K 模式的状态按功能语言更新（如本票无对外可见变化，可注明“未变化”）
- [x] 审查发现按 `agent-prompts.md` 第 6 节追加到本票 Comments，逐条写明实现者和发现者（A、B、C）

## Comments

### 实现与验证

- 门禁 `claim`、`release-hold` 及 `reconcile` 的预期文件统一使用 `jobmanifest.NewIdentity`，托管者为 `mini-ai-gate`。任务 ID 收紧为规范小写 UUID v4，轮次为正整数。旧输入 `42`、轮次 0 会被拒绝。名称 63 字符通过，64 字符拒绝，不截断。实验 Job 和 Pod 保留归属标签，Job 不带 `result-sync`。
- Linux amd64，Go 1.27.5，Node.js 24.14.1。修复前后 `make check`、`make smoke`、`make e2e` 均通过。对临时空库执行 `.local/bin/platform --db "$tmp/platform.db" --mode=k8s` 退出 1，提示该模式尚未实现。未改平台启动逻辑或 CI 配置。目录规划 §2 和本地章程 M0 已同步，章程按仓库约定留在 Git 忽略目录。
- `go test -count=1 -run TestDependencyDirection ./internal/scheduler ./internal/k8s` 通过。临时 Go overlay 在 domain 引入 SQL、HTTP 和第三方 UUID 包，调度器测试逐一报错。在 k8s 引入 store 后，测试同时检出 store 和间接依赖的 SQL。
- 四个实测脚本均通过 Bash 语法检查，离线执行其源码摘要步骤，覆盖入口、集群模块和映射。认领与对账脚本各自指定的 7 个顶层测试均实际通过。缺少单个测试、选错包和同名跨包的反例均被拒绝。

### 条件 3–5 离线核对

在仓库根目录执行下列命令，沿用 `docs/evidence/k8s-gate.md` 所列 kind 模拟 GPU 原始记录。未重建集群，未用新二进制在真实 API server 上重新验证写入、通知连续性或调度，也未验证真实 GPU。

| 条件 | 命令 | 观察 |
|---|---|---|
| 3 | `node scripts/kind/check-claim.mjs .local/reports/k8s-gate/058` | 超时为 Unknown，创建和再次认领的 UID 相同，冲突、删除中分别为 Conflict、Terminating，保护移除后对象消失。 |
| 4 | `node scripts/kind/check-watch.mjs .local/reports/k8s-gate/046` | Node、Job、Pod 各 4 个关键通知与快照或删除记录吻合。 |
| 5 | `node scripts/kind/check-reconcile.mjs .local/reports/k8s-gate/064` | 重启与恢复连接后均为 Mismatch、Missing、Match、Match、Extra。空列表和列举失败均为 4 个 Unknown。 |
| 5 补充 | `node scripts/kind/check-terminating.mjs .local/reports/k8s-gate/068` | 按原实验判据输出 FAIL、退出 2，复现已知反例。旧 Pod 进入 Failed 后新 Pod 绑定，比旧对象的 DELETED 通知早 711 ms。条件 5 按上述只读对账路径通过。 |

另用本地 HTTP 模拟服务把 058 和 064 的快照返回给迁移后编译的门禁，核对创建、认领、冲突、删除中的结果与 UID，以及空列表、重启和恢复后的全部分类行，均与原记录一致。离线反例脚本 `scripts/kind/test-watch-replay.sh 046`、`scripts/kind/test-reconcile-replay.sh 064`、`scripts/kind/test-terminating-replay.sh 068` 均通过，分别拒绝 8、4、13 组损坏记录。仅用临时 kubeconfig 提供脚本要求的 `kind-mini-ai-gate` 上下文名，未访问集群。

### 内部审查与修复

- 实现者 A，发现者 A（规范审查）。旧版示例不再有效，首次提交标题漏标不兼容变更。已按 AGENTS.md 加 `!` 并核对代码树未变。
- 实现者 A，发现者 A（规范审查）。四处重复单条 Running 预期 JSON。已合并为 `expectedRunningJob`，对账用例通过。
- 实现者 A，发现者 A（规范审查）。迁移后实验 Job 和 Node 监听分别维护 GPU 节点标签键。已共用 `k8s.GPUNodeLabel`，独立清单核对通过。
- 实现者 A，发现者 A（脚本反例）。先在集群包执行 TestCreateOrClaim，再在入口包误选同名测试，共用的 fake.log 会掩盖第二次零测试。已仅断言本次输出，保留合并日志。原反例现在失败。
- 实现者 A，发现者 A（观测测试反例）。用临时 overlay 放开首次通知时，原有空列表样本未检出错误。已在普通和流式首次列举中提供已有 Pod，注入后能检出多余通知。移除注入后 `go test -race -count=10 -run '^TestWatch' ./internal/k8s ./cmd/k8s-gate` 通过。
- 规格审查未发现其他缺项。本轮为 A 内部审查，未进行 B、C 外部审查。

### 后续工单

- 留给 02：平台 informer 只与门禁共享命名空间和标签选择器的构造方式。平台使用配置的命名空间及托管者 `mini-ai-platform`，Node 用 `k8s.GPUNodeLabel` 过滤。门禁 `WatchResources` 忽略首次列举并在需要重新列举时退出。平台须处理首次同步，断流（含 410）后重新列举、入队并继续监听。
- 留给 04：`k8s.CreateOrClaim` 接收调用方构造的 Job，门禁只在 AlreadyExists 后读取，同名对象正在删除时优先报告 Terminating。平台用 `jobmanifest.NewJob` 的 Managed 形态，还须处理创建超时后的直接读取和缓存命中认领，核对名称、三个归属标签及删除时间戳。保留门禁超时返回 Unknown 的行为。
- 留给 05：`k8s.ReleaseHold` 仅清理正在删除的门禁夹具，使用 Update 移除 `gate-hold`。平台须先提交终态，再用带 UID、归属标签和目标位置校验的 JSON Patch 移除 `result-sync`，无需等到 Job 开始删除。
- 留给 06：068 说明 Pod 进入终态后 GPU 即可被重新调度。取消仍要在缓存清空后按任务 ID 和托管者直接列举 Job 与 Pod，二者均为空且无未返回的创建请求，才可在锁内复核状态并完成取消。门禁 `Reconcile` 将空列表归为 Unknown，仅用于只读分类。

### 外部审查与复核

- 实现者 A，发现者 B（共享测试夹具）。用临时 Go overlay 排除 `reconcile_test.go` 后，认领测试因找不到 `testIdentity`、`testPrefix` 和 `namespace` 编译失败。已将共享定义原样移到 `internal/k8s/gate_fixtures_test.go`。相同条件下认领、解除保护和观测测试通过。
- 实现者 A，发现者 B（本地章程 M0）。核对 CI、Makefile 和依赖测试后，确认“尚未落地”与正文矛盾。小标题已改为“当前检查与复现入口”，原先失败的 M0 一致性检查通过。章程由 Git 忽略，仅在本地更新。
- 实现者 A，提出者 B（标签键）。两个包确实各自写出四个键。按规格保留门禁只复用映射身份构造的边界，未新增映射导出常量。临时逐个改动 `internal/k8s` 的三个归属键和 GPU 节点键，前三次均由 `TestJobOwnership` 检出，最后一次由 `TestWatchJobIdentity` 检出。
- 实现者 A，提出者 B（工单流程）。按本次任务明确约定，在内部审查和修复后更新状态，并将交接要求同步到目标工单。保留 `resolved`。复核 02、04、05、06 的差异，均只在 Comments 追加一条交接说明，未修改状态或验收范围。
- 回归通过。执行了 `KUBECONFIG=/dev/null go test -race -count=1 ./internal/jobmanifest ./internal/k8s ./cmd/k8s-gate ./internal/scheduler` 和 `make check`。
