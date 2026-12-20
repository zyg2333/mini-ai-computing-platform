# 06 kind 实测 · Job 截止时间与终止宽限

[工单 03](../../.scratch/k8s-design/issues/03-kind-deadline-and-grace.md)使用[规格](../../.scratch/k8s-design/spec.md)审定的独立 [S1](../../internal/jobmanifest/testdata/S1.yaml)。结论适用于这份 Job 和下述集群，平台未参与实验。

## 环境与复跑

2026-12-20，WSL2，Docker 29.10.2，kind v0.33.0，节点镜像 `kindest/node:v1.37.0`，kubectl v1.37.4，Node.js v24.14.1。专用 `mini-ai-gate` 集群的控制面带 NoSchedule 污点，两个工作节点的模拟 GPU 容量和可分配量分别为 4/4、2/2。三个节点均预装 S1 指定的 BusyBox digest。没有 device plugin 或真实 GPU。

在仓库根目录用 Bash 执行。若还没有专用集群，先按[门禁的从零复跑](k8s-gate.md#从零复跑)建群并保留。已有集群可直接执行下面的命令。第一条脚本运行实验 1、3，第二条单独演练中断。

```bash
export KUBECONFIG="$PWD/.local/k8s-gate.kubeconfig"
scripts/kind/test-design.sh "$(date +%Y%m%d%H%M%S)"
scripts/kind/test-design.sh "$(date +%Y%m%d%H%M%S)" --interrupt
```

[入口](../../scripts/kind/test-design.sh)核对当前 context，并向 kind 重新获取专用凭据。运行编号至少三位且不重复。原始输出在本地 `.local/reports/k8s-design/<运行编号>/`，含 `run.log`、`nodes.json`、提交副本、API 响应、带接收时间的 Pod watch 事件和清理快照。以下时刻均为 UTC。

入口在缺少 `mini-ai-platform` 命名空间时创建它。[实验脚本](../../scripts/kind/design.mjs)在每项实验前检查同名 Job 和带平台托管者标签的命名空间资源，发现冲突就停止。脚本只给提交副本中的 Job 和 Pod 模板添加本轮随机标签 `mini-ai-platform.io/design-run`。从创建前空 Pod 列表的资源版本开始 watch，按所属 Job 的 UID 核对归属。删除前核对名称、归属标签和 UID，并在后台级联删除请求中携带 UID 前置条件。每项结束时检查本轮 Job 和 Pod 均已消失，再核对节点。脚本保留命名空间和集群供复跑。本次取证结束后已用门禁的 `scripts/kind/clean.sh` 删除专用集群，原有的 `kind` 集群未改动。

## 中断清理（010）

运行 `scripts/kind/test-design.sh 010 --interrupt`。脚本在同一命名空间预置一个暂停的对照 Job，只有单独的 `design-control` 标签。S1 创建命令只返回名称，07:53:45.180 脚本在记录 UID 前向自身发出 SIGINT。清理逻辑按本轮标签和名称重新列举，找回 UID `fea73718-bf03-4d94-a068-fdf53b890062`，再次读取对象并核对任务 ID、轮次、本轮标签、无托管者标签和 UID 后删除。

`interrupt.cleanup.json` 中 `items` 为空。`control.created.json` 与 `control.survivor.json` 的 UID 均为 `d50adbec-18c2-4507-a3a7-b631fa360479`，后者无删除标记。断言通过后，脚本单独删除对照 Job，`control.cleanup.json` 也为空。两次清理后均通过三节点校验。对照 Job 删除前后的本机时钟读数有回退，归属和清理结果按 UID 和 API 快照核对。

### 隔离和中断的反例检查

- 005 在 004 仍有同名 Job 时启动，007 在命名空间中有带平台托管者标签的 ConfigMap 时启动。两次初始检查分别报 `same-name Job exists` 和 `platform-managed objects exist`，按预期退出 1，既有对象 UID 保持不变。
- 006 在阻塞 Pod 和 S1 同时存在时收到进程组 SIGINT，清理通过。008 先向入口发送 SIGTERM，再在清理 S1 时向前台进程组发送 SIGINT，打断了删除请求。按本轮标签、名称和 UID 核对后单独清除了残留的 S1。修复后驱动与清理命令使用独立进程组，入口只向驱动转发中断。009 重做双重中断，`deadline.cleanup.json` 为空，节点校验通过。
- 早期运行 002、004 的 `*.before.json` 中资源版本为空，无法排除 watch 启动时漏掉事件。保留这两轮原始输出。从 011 起，判定实验结果要求从原始 PodList 取得非空 `resourceVersion` 再启动 watch。

## 实验 1 · 截止时间计入 Pending（011）

运行 `scripts/kind/test-design.sh 011`。07:54:03.591 确认门禁 [4-GPU 阻塞清单](../../deploy/kind/manifests/gpu-4.yaml)的 Pod 已绑定到 `mini-ai-gate-worker` 并处于 Running，07:54:03.713 开始创建 S1。Pod watch 从版本 2589 开始。

**通过。** 从 ADDED 到 DELETED，四条事件中的 Pod UID 相同，阶段均为 Pending，`spec.nodeName` 始终为空。Job 的 `status.startTime` 为 07:54:03，`FailureTarget=True` 出现在 07:56:03（+120 秒），`Failed=True` 出现在 07:56:04（+121 秒），二者原因均为 `DeadlineExceeded`。见 `blocker.running.json`、`deadline.before.json`、`deadline.pods.jsonl`、`deadline.start.json` 和 `deadline.final.json`。

判据取 `FailureTarget` 或 `Failed` 中原因为 `DeadlineExceeded` 且状态为 True 的最早 `lastTransitionTime`，要求相对 `startTime` 为 110–130 秒，另记最终失败时间。到第 300 秒仍无失败条件判为不成立。缺少阻塞前提或完整观察时不下结论。

第 3 问的未调度排查命令在早期运行 004 期间核对过。`pending.txt` 保存 `get pods -o wide`、`describe pod`、节点标签和 4-GPU 节点的 `describe` 输出。Pod 的 NODE 为 `<none>`，`PodScheduled=False`，FailedScheduling 消息含 `2 Insufficient nvidia.com/gpu`。另在终端核对了节点的 custom-columns、Pod 条件和 Job 状态的 jsonpath，看到两个工作节点分别有 4、2 个可分配 GPU，Pod 条件原因为 `Unschedulable`，Job 已有起始时间。

## 实验 3 · 终止宽限（011）

**通过。** 实验 1 清理完毕后，脚本从资源版本 2824 开始 watch 并重新创建 S1。07:56:10.349 观察到 Pod 和容器 `task` 已在 4-GPU 节点运行，随后按 kubectl 默认的后台级联策略删除 Job。见 `grace.running.json`、`grace.delete.json` 和 `grace.pods.jsonl`。

| 观察 | UTC 时刻或字段值 |
|---|---|
| 发起 Job 删除 | 07:56:10.693 |
| 首次观察到 Pod 删除标记 | 07:56:10.806 |
| 此时的 `deletionGracePeriodSeconds` | 5 |
| 此时的 `deletionTimestamp`（宽限截止时刻） | 07:56:15 |
| 容器 `finishedAt` 与退出码 | 07:56:15，137 |
| 观察到 Pod 消失（DELETED） | 07:56:16.474 |

宽限为 5 秒，退出码为 137，`finishedAt` 与宽限截止时刻的绝对差为 0 秒，符合不超过 3 秒的判据。后续事件中的 `deletionTimestamp` 变为 07:56:16，判定使用首次观察到的字段值。从发起删除到收到 DELETED 共 5.781 秒，只作观察。011 的 `deadline.cleanup.json` 和 `grace.cleanup.json` 均无残留 Job 或 Pod，两次清理后节点校验均通过。

## 修复后复测（012、013）

2026-12-20，`scripts/kind/test-design.sh 012 --interrupt` 通过，对照 Job 的 UID 保持不变。`scripts/kind/test-design.sh 013` 在确认阻塞容器 `hold` 已有有效的 `running.startedAt` 后创建 S1。S1 的 Pod 未绑定节点，两个失败条件分别出现在第 120、121 秒。终止宽限为 5 秒，退出码 137，`finishedAt` 与首次记录的宽限截止时刻均为 08:18:54。两轮均清理完毕，节点校验通过。

013 结束后已用 `scripts/kind/clean.sh` 删除本次重建的专用集群。

## 中断演练的初始检查（014–016）

2026-12-20，重新建群后，在 `mini-ai-platform` 命名空间创建 ConfigMap `preflight-test`，加上 `mini-ai-platform.io/managed-by=mini-ai-platform` 标签。两次运行 `scripts/kind/test-design.sh 新编号 --interrupt` 都因检测到托管对象退出 1。

- 014 在初始检查前已创建对照 Job，随后将它删除。见 `control.created.json` 和 `control.cleanup.json`。
- 015 把检查提前到创建对照 Job 前。日志没有创建记录，未生成对照 Job 的提交副本。ConfigMap 仍在，命名空间内无 Job 或 Pod。
- 移除测试 ConfigMap 后，`scripts/kind/test-design.sh 016 --interrupt` 通过。先完成初始检查，再创建对照 Job。中断后找回 S1 的 UID 并清理，对照 Job 的 UID 未变。两次清理快照均为空，节点校验通过。

## 截止时间与终止宽限复测（017）

2026-12-20，`scripts/kind/test-design.sh 017` 通过。016、017 的 `run.log` 均记录了本轮使用的 7 个脚本和 3 份清单的 SHA-256。

- 实验 1 的 Job 于 08:36:12 开始计时，Pod 始终未绑定节点。08:38:12 出现 `FailureTarget=True`，08:38:13 出现 `Failed=True`，原因均为 `DeadlineExceeded`。
- 实验 3 在 08:38:19.909 发起删除，08:38:20.030 首次观察到删除标记，宽限为 5 秒。`deletionTimestamp` 与 `finishedAt` 均为 08:38:25，退出码 137。08:38:26.082 观察到 Pod 消失，耗时 6.173 秒，仅作观察。
- 两项清理快照均为空，节点校验通过。确认命名空间没有 Job 或 Pod 后，用 `scripts/kind/clean.sh` 删除了专用集群，原有的 `kind` 集群保留。

## 离线核对与未验证项

运行 `node --test scripts/kind/design-deadline.test.mjs scripts/kind/check-design.test.mjs` 可离线核对判据。`make test` 已包含这些测试。300 秒未出现失败条件的情形用模拟时钟验证。Job 查询和 Pending 排查共用观察时限，耗尽时间时保留最近一次成功查询的 Job。此时脚本在清理前停止 watch，离线核对先报告缺少失败条件。判定通过仍要求完整的 Pod 事件和原因一致的最终失败条件。

若宿主机校时导致 Pod 观察时间回退，核对器会拒绝这组证据。请在时钟稳定后用新编号复跑。010 的回退发生在中断演练的对照清理阶段，未用于实验 1、3 的计时。

保留本地原始输出时，可用[核对脚本](../../scripts/kind/check-design.mjs)重算两个判据。下例使用 017，也可换成 011、013 或新一轮的编号。

```bash
node scripts/kind/check-design.mjs .local/reports/k8s-design/017 deadline
node scripts/kind/check-design.mjs .local/reports/k8s-design/017 grace
```

两个实验都用独立 S1。未等待独立 Job 自行完成或 TTL 清理，也未模拟 Pending 后才开始运行的任务。托管 Job 的 TTL 与删除保护待[工单 04](../../.scratch/k8s-design/issues/04-kind-ttl-and-finalizer.md)实测。平台的失败回写、额度归还、取消耗时待 08K 集成验证。
