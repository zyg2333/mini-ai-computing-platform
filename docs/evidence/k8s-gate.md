# Kubernetes 可行性实验

[规格与判定口径](../../.scratch/k8s-feasibility/spec.md) · [工单 01](../../.scratch/k8s-feasibility/issues/01-gate-cluster-and-simulated-gpu.md) · [工单 02](../../.scratch/k8s-feasibility/issues/02-extended-resource-scheduling.md)

## 环境与计时

- 2026-12-17，UTC−06:00。首次执行 `kind create` 为 06:53:28（运行 002）。按开发者要求顺延两小时，**四小时预算从 08:53:28 开始，12:53:28 截止**。日志使用实际时间，重建不重置预算。
- WSL2，Linux 6.6.87.2，linux/amd64，24 核，约 15.5 GiB，cgroup v2。`fs.inotify.max_user_instances` 保持 128。
- Docker 客户端和服务端 29.10.2，containerd 镜像存储。kind v0.33.0，节点镜像 `kindest/node:v1.37.0`，kubectl v1.37.4，Go 1.27.5，Node.js v24.14.1。
- 在专用 kind 集群和同名命名空间 `mini-ai-gate` 上测试。仅向 Node 的 `status.capacity` 合并写入 `nvidia.com/gpu`，轮询等待 kubelet 同步 `allocatable`。没有使用真实 GPU 或设备插件。
- 原始记录在本地 `.local/reports/k8s-gate/<运行编号>/`，不入 Git。

## 条件 1 · 重建与模拟 GPU

**实现者实测通过，待开发者按[工单 07](../../.scratch/k8s-feasibility/issues/07-developer-rerun-cluster-setup.md) 复跑判定。** 最新两轮为 011 和 012。重复登记没有改变数量，重启两个工作节点后分别保持 4 和 2 个模拟 GPU。

### 从零复跑

在 Git 仓库根目录用 Bash 执行。需要 Docker、kind、kubectl、Node.js、tar、sha256sum 和上述本地镜像。每次运行会删除并重建 `mini-ai-gate`，[建群脚本](../../scripts/kind/up.sh) 同时创建同名命名空间。以下命令只在子 Shell 中选择实验配置，不改默认配置。

运行编号至少三位，须未被占用。开发者复跑一轮执行 101 即可。复核完整条件 1 时再执行 102，第二轮的 `--restart` 会重复登记并校验，核对两个容器的 kind 集群标签后重启它们，最后等待新心跳并再次校验。

```bash
(
    set -euo pipefail
    mkdir -p .local
    export KUBECONFIG="$PWD/.local/k8s-gate.kubeconfig"
    if ! kubectl config current-context >/dev/null 2>&1; then
        kubectl config set current-context kind-mini-ai-gate
    fi
    scripts/kind/test-cluster.sh 101
    scripts/kind/test-cluster.sh 102 --restart
    scripts/kind/clean.sh
)
```

[复测脚本](../../scripts/kind/test-cluster.sh) 在每次清理后确认集群已不存在，再在专用配置中设置建群所需的 context 名。`clean.sh` 单独运行时仅执行 kind 删除，保留 kind 移除实验 context 的行为。需要继续在实验集群上操作时，省略最后的清理，在后续 Shell 中选择相同的 `KUBECONFIG`。

每次运行目录包含 `run.log` 和 `nodes-initial.json`。重启轮另有 `nodes-before-restart.json`、`nodes-after-restart.json`。日志记录 HEAD、脚本和声明的工作区状态及 SHA-256。只读校验对照每个工作节点的容器启动时间与 Ready 心跳时间。工作节点未就绪或心跳过旧时返回 2，重启步骤最多轮询 360 秒。心跳已更新但 GPU 数量不符时返回 1，保留失败现场。

### 镜像导入

本机的 `busybox:latest` 匹配 `busybox@sha256:850f8d5ddea5167d5818f023fbbf809d9dcffc9d3c844e597e26b27b401ab7d5`。运行 002 调试时，`kind load docker-image busybox:latest --name mini-ai-gate` 尝试导入所有架构，报 `ctr: content digest sha256:f889ba6e…: not found`。单独按平台导出后，节点上只有 amd64 清单的 digest，按原索引 digest 查询失败。

[建群脚本](../../scripts/kind/up.sh) 在两轮验收中都自动执行了同一回退步骤。用 `docker image save --platform linux/amd64` 导出本机平台的内容，从本地原镜像补回索引，逐节点用 `ctr -n k8s.io images import --local --platform linux/amd64 --base-name docker.io/library/busybox --digests -` 导入。三个节点内的 `crictl inspecti` 均能按完整的 `docker.io/library/busybox@sha256:850f8d5d…` 引用查询成功。没有手工补装或从网络拉取镜像。

### 首次验收记录

运行 004 和 005 均依次执行 `scripts/kind/clean.sh`、`scripts/kind/up.sh`、`scripts/kind/setup-gpu.sh`、`scripts/kind/verify.sh`。旧版记录器的 `run.log` 保存完整命令输出，`nodes-*.log` 保存 `kubectl --context kind-mini-ai-gate get nodes -o json` 的快照。

| 运行 | 时间 | 结果 |
|---|---|---|
| 004 | 06:59:23–07:00:29 | 删除后只剩原有的 `kind`。从零建群，命名空间 Active，登记与校验成功 |
| 005 | 07:00:39–07:01:50 | 同样从零建群并通过校验。再执行一次 `scripts/kind/setup-gpu.sh` 和 `scripts/kind/verify.sh`，两次校验一致 |
| 005 重启 | 07:01:51–07:02:02 | `docker restart mini-ai-gate-worker mini-ai-gate-worker2` 后重新校验通过，登记保持，无需恢复 |

两轮都观察到了从只写入 capacity 到 allocatable 同步的过程。以下摘自 005 的 `run.log`，省去中间相同的轮询结果。

```text
GPU capacity/allocatable: mini-ai-gate-worker=4/ mini-ai-gate-worker2=2/
GPU capacity/allocatable: mini-ai-gate-worker=4/4 mini-ai-gate-worker2=2/2
node/mini-ai-gate-worker patched (no change)
node/mini-ai-gate-worker2 patched (no change)
```

重启后每两秒读取一次节点状态，限时 360 秒。首次读到的两个 Ready 心跳都早于容器启动时间。等到两个节点均 Ready，且各自的 `lastHeartbeatTime` 晚于 `docker inspect` 给出的 `StartedAt`，才运行 `scripts/kind/verify.sh`。两个新心跳分别为 13:01:55 和 13:01:56 UTC。详见 005 的 `restart.log`、`before-restart.json` 和 `after-restart.json`。

```text
OK mini-ai-gate-control-plane Ready=True control=true gpu-node=- capacity=- allocatable=- taints=[{"effect":"NoSchedule","key":"node-role.kubernetes.io/control-plane"}]
OK mini-ai-gate-worker Ready=True control=false gpu-node=true capacity=4 allocatable=4 taints=[]
OK mini-ai-gate-worker2 Ready=True control=false gpu-node=true capacity=2 allocatable=2 taints=[]
```

### 反例检查

- 004 和 005 的两个工作节点分别为 `node-a`、`node-b`，只有这两个节点带 `mini-ai-platform.io/gpu-node=true`。两轮均无需手工补命令，未出现仅有 capacity 就判成功、两轮不一致或重启后静默清零。
- 在单独的运行 003 中故意设置错误的平台标签、移除控制面 NoSchedule 污点、将第二个工作节点的 GPU 清零。校验逐项输出 FAIL 并以 1 退出。恢复 capacity 的短暂窗口内，`capacity=2 allocatable=0` 同样被拒绝。同步后再次通过，见 `003/negative.log`。
- 空 context 和 `kind-unrelated` 下四个脚本都拒绝运行，见 `000/guard.log`。实验前后默认 context 均为 `kind-kind`。

### 评审后复测与清理

合并轮询逻辑后，运行 006（07:04:45–07:05:51）和 007（07:05:53–07:07:16）分别重复了 004 和 005 的步骤。两次都自动回退到按平台导入，三个节点均能按指定 digest 找到镜像。007 重复登记均返回 `patched (no change)`，两个工作节点在重启后分别于 13:07:12 和 13:07:13 UTC 上报新心跳，仍为 4/4 和 2/2。

对照 004–007 的十份快照，重建时三个节点的 UID 都改变，重启容器时 UID 不变。就绪状态、标签、污点和 GPU 数量一致，见 `000/snapshot-checks.log`。运行 008 于 07:07:29 清理完成，`kind get clusters` 只列出原有的 `kind`。

### 独立评审后的回归验证

004–007 的原日志未记录 HEAD，当时等待新心跳的步骤也只保存在本地。不能凭这些日志确定运行时的代码版本。009 用 005、007 保存的容器启动时间和重启前后快照回放，复现了旧校验脚本将重启前的 Ready 判为成功的问题。修复后旧心跳返回 2，新心跳且数量正确时返回 0。另测了只有一个工作节点心跳过旧，以及新心跳下 GPU 被清零的情形，后者返回 1。清理对照测试用独立临时配置确认，修复后和原生 kind 一样，不再写回已删除的 context 名。详见 `009/` 下的 `stale-*.log`、`replay-checks.log` 和 `clean-*.log`。

运行 010 用工作区版本验证了复测入口。以下两轮的 HEAD 均为 `f512edd10f4876b61dd9f1b00a7165df3e90405b`。对照该提交，集群声明和脚本共七个文件的 SHA-256 均与两份 `run.log` 一致。两轮节点 UID 均不同，012 内重启前后 UID 不变，见 `009/check-runs.log`。

| 运行 | 实际命令 | 时间 | 结果 |
|---|---|---|---|
| 011 | `scripts/kind/test-cluster.sh 011` | 08:40:25–08:41:35 | 重建、镜像导入、登记和校验通过 |
| 012 | `scripts/kind/test-cluster.sh 012 --restart` | 08:41:35–08:43:03 | 重建通过，重复登记均无变化。重启后工作节点一度报告 Ready=False，轮询至两个节点都以新心跳报告 Ready=True 才通过 |

012 的两个容器分别在 14:42:50.370 和 14:42:52.007 UTC 启动，通过校验时的 Ready 心跳为 14:43:03 和 14:42:54 UTC，GPU 为 4/4 和 2/2。首个工作节点恢复 Ready 时仍有临时 NoExecute 污点，随后只读复查时已消退。08:43:44 清理完成，默认 context 仍为 `kind-kind`，实验配置的当前 context 为空，见 `012/final-check.log` 和 `012/cleanup.log`。

## 条件 2 · 扩展资源参与调度

**实现者实测通过，待开发者判定。** [工单 08](../../.scratch/k8s-feasibility/issues/08-evidence-summary-and-handoff.md) 跟踪判定结果。集群按单节点可用 GPU 数筛选节点，不保证 Best Fit。

### 命令与复跑

2026-12-17 用 `scripts/kind/test-cluster.sh 029` 重建并校验专用集群（09:15:05–09:16:12）。后续实验可直接复用。若集群不存在，先按条件 1 的[从零复跑](#从零复跑)步骤执行到 101，保留集群。在仓库根目录选择专用配置，运行编号换成未占用的至少三位数字。

```bash
(
    set -euo pipefail
    export KUBECONFIG="$PWD/.local/k8s-gate.kubeconfig"
    scripts/kind/test-scheduling.sh 103
)
```

[调度脚本](../../scripts/kind/test-scheduling.sh) 等待工作节点的污点消退，给[固定清单](../../deploy/kind/manifests/)的 Job 元数据加上本轮 UUID 和用例标签，再依次执行 `kubectl create -f`。放置约束只有 `mini-ai-platform.io/gpu-node=true`。各阶段最多轮询 90 秒，按本轮标签前台级联删除 Job 后最多轮询 60 秒。脚本保留集群，单独结束实验时可在同一配置下执行 `scripts/kind/clean.sh`。

### 评审修复后的实测

以下两轮的脚本及清单 SHA-256 均与提交 `78db30cd29c698bcb7397d5a09a35b6cda951bc5` 一致。A 和 B 分别为 `mini-ai-gate-worker` 和 `mini-ai-gate-worker2`。两轮 `kubectl describe nodes` 的 Allocated resources 中，GPU Requests 均如下表，节点登记数始终为 4 和 2。

| 阶段 | A / B 已申请 GPU | 调度结果 | 034 的 Pod | 035 的 Pod |
|---|---|---|---|---|
| four | 4 / 0 | 4-GPU Pod 在 A 运行 | `gpu-4-f9zpv-dmklv` | `gpu-4-b88ql-8lm4w` |
| saturated | 4 / 2 | 2-GPU Pod 在 B 运行 | `gpu-2-tl2bs-6bwf2` | `gpu-2-bspsr-swzrf` |
| full | 4 / 2 | 1-GPU Pod 未绑定，Pending | `gpu-1-mzxwg-9xmxg` | `gpu-1-fd7c8-92pqr` |
| control | 4 / 2 | 无 GPU 请求的对照 Pod 在 B 运行，1-GPU Pod 仍 Pending | `control-4zjzl-f2lxz` | `control-jqgzh-vdcd4` |
| released | 1 / 2 | 删除首个 4-GPU Job 后，原 1-GPU Pod 在 A 运行 | UID 前缀 `916c4bff` 不变 | UID 前缀 `268c3104` 不变 |
| free | 1 / 0 | 删除 2-GPU Job，空闲总量为 5 | A 空闲 3，B 空闲 2 | A 空闲 3，B 空闲 2 |
| fragmented | 1 / 0 | 再次提交 4-GPU 清单，Pod 未绑定，Pending | `gpu-4-b9rft-zch95` | `gpu-4-bx69s-qkpld` |
| rechecked | 1 / 0 | 删除对照 Job 后，原 4-GPU Pod 仍 Pending | 同一 Event 计数 1 → 2 | 同一 Event 计数 1 → 2 |

两轮满载和碎片阻塞时，Pod 均为 `PodScheduled=False`、`reason=Unschedulable`。按 Pod UID 匹配到 default-scheduler 的 FailedScheduling 事件。以下时间为 UTC，碎片行包含两次失败的时间，末行为四个事件共有的消息首句。

```text
034  15:22:27           gpu-1-mzxwg-9xmxg.18f213c729ae13fd
034  15:22:42–15:22:46  gpu-4-b9rft-zch95.18f213ca94c6fbb0
035  15:23:04           gpu-1-fd7c8-92pqr.18f213cfbcd698bd
035  15:23:19–15:23:23  gpu-4-bx69s-qkpld.18f213d3505ac091
0/3 nodes are available: 1 node(s) had untolerated taint(s), 2 Insufficient nvidia.com/gpu.
```

- `scripts/kind/test-scheduling.sh 034`（09:22:11–09:22:51）和 `scripts/kind/test-scheduling.sh 035`（09:22:52–09:23:31）都退出 0。逐阶段汇总所有命名空间内已绑定、未终止 Pod 的 GPU 请求，与分配表一致。没有超额分配，控制面没有 GPU Pod。
- 只有控制面带 NoSchedule 污点。两个工作节点均无污点，事件未报告 CPU 不足。阻塞的 Pod 尚未绑定节点，未进入镜像拉取阶段。两个工作节点均实际运行过条件 1 预装的同一 BusyBox digest，所有清单均使用 `imagePullPolicy: Never`。
- 每轮的 `run.log`、清单、创建响应、各阶段的 `*.pods.json`、`*.pods.txt`（含节点）、`*.events.json`、`*.nodes.json` 和 `*.nodes.txt` 留在本地同编号目录。结束时命名空间内无 Job 或 Pod，`scripts/kind/verify.sh` 通过。保留 029 集群供后续条件使用，默认 context 仍为 `kind-kind`。

### 回归检查与历史记录

- `scripts/kind/test-scheduling-interrupt.sh 033` 在满载时向整个进程组发送 SIGINT，实验脚本退出 1，三个 Job 均已删除，日志末行完整。修复前 030 退出 141，检查时还有两个 Job，由测试回收。
- `scripts/kind/test-scheduling-replay.sh 035` 用同一轮的快照验证三种结果。新增失败通过，复用旧事件继续轮询，改名后替换 Pod 仍被拒绝。复查要求相对首次碎片快照出现新的失败 Event 或原事件计数增加，不据此推断对照 Job 删除与调度重试的因果关系。
- 018、020 为初验，026、027 为上次评审修复后的两轮。历史中断、同前缀隔离和临时污点检查见 013、019、021–025。此次脚本哈希、分配量和类型检查见 `028/check-revisions.log`、`028/audit.log` 和 `028/typecheck.log`。

## 条件 3 · 确定名称与同名处理

**未确认**。未运行创建与认领用例。

## 条件 4 · 观察变化

**未确认**。未采集 informer 的 watch 通知。

## 条件 5 · 重新列举与最小对账

**未确认**。未运行停机、重新列举与对账实验。

## 未验证项

开发者独立复跑见工单 07，尚未执行。设备分配、真实 GPU、终止期调度和平台集成均未验证。本记录不作 K/S 路线判定。
