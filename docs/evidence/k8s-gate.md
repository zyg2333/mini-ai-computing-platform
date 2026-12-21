# Kubernetes 可行性实验

> 本文把 Kubernetes 可行性验证称为“门禁”。条件编号标识要验证的问题，运行编号标识一次执行。三位数字或时间戳形式的运行编号对应本地 `.local/reports/k8s-gate/<运行编号>/`。

## 条件 1–5 实测汇总

[工单 08](../../.scratch/k8s-feasibility/issues/08-evidence-summary-and-handoff.md) 记录条件 2–5 的开发者判定与复核，2026-12-17 已全部收到。路线 K 指增加 Kubernetes 执行模式，路线 S 指保留模拟执行并做节点保护参数扫描与只读集群观察。选择依据见 [ADR-0001](../adr/0001-kubernetes-execution-mode.md)。

| 条件 | 实测结果 | 一句话依据 | 缺失的实验条件 | 开发者判定或复核意见 | 运行编号 |
|---|---|---|---|---|---|
| [1 重建](#条件-1--重建与模拟-gpu) | 通过 | 两轮从零建群均通过校验，重复登记和重启后两个工作节点的容量与可分配量仍为 4/4、2/2。 | 无 | 通过，[独立复跑](#开发者复跑)无需补手工命令 | 011、012、101 |
| [2 调度](#条件-2--扩展资源参与调度) | 通过 | 满载和碎片场景均因单节点 GPU 不足而阻塞，释放 4 个 GPU 后原先等待的 1-GPU Pod 获调度。 | 无 | 通过，满载和碎片场景都因 GPU 不足 Pending | 034、035 |
| [3 同名处理](#条件-3--确定名称与同名处理) | 通过 | 创建后重试认领同一 UID，冲突对象版本不变，删除中的对象未被认领，连接超时返回 `Unknown`。 | 无 | 复核通过，同名重试认领到同一 UID，冲突对象未被改动，网络故障报告 `Unknown`；归属不符且正在删除时按删除优先报告 `Terminating` | 054、058 |
| [4 观察](#条件-4--观察变化) | 通过 | informer 观察到的可分配 GPU 数 2 → 3 → 2、Job 和 Pod 状态变化与快照相符，watch 记录删除通知，空列表确认对象已消失。 | 无 | 通过，watch 通知按序观察到节点、Job、Pod 变化 | 042、045 |
| [5 重启对账](#条件-5--重新列举与最小对账) | 通过 | 重启后的只读对账正确识别了停机期间的变化，空列表和列举失败时四个预期对象均为 `Unknown`。 | 无 | 通过，重启后列举正确识别了停机期间的四种变化，空列表和列举失败都只报 `Unknown` | 063、064 |
| 6 本人能力 | 通过 | 记录保存在本地，不入库。 | 无 | 通过 | — |

- **条件 5** 以条件 3、4 通过为前提。063、064 用 `claim` 创建第 4 轮 Job。若条件 3 未通过，改用 `kubectl` 预置对象的[运行 062](#反例检查与原始证据)，仅作路线 S 的只读观察证据。
- **未通过**的只有[工单 06 的补充实验](#补充证据--终止期调度失败)。实验条件齐全，但 065–068 的 `watch.log` 和 `binding.json` 均显示新 Pod 绑定时旧 Pod 已 Failed、尚未删除。开发者判定保持“未通过”：不成立的是规格对事件顺序的假设，调度器在旧 Pod 进入终态时即释放 GPU，不等对象删除。对路线 K 的影响见[补充证据](#补充证据--终止期调度失败)。
- **未确认**的实测项为零。条件 2–5 的开发者判定与复核已记录在表中。

按表中运行编号查阅对应目录中的 `run.log` 和原始输出。点击条件名称可查看对应的命令、快照文件名和反例检查。

[规格与判定口径](../../.scratch/k8s-feasibility/spec.md) · [工单 01](../../.scratch/k8s-feasibility/issues/01-gate-cluster-and-simulated-gpu.md) · [工单 02](../../.scratch/k8s-feasibility/issues/02-extended-resource-scheduling.md) · [工单 03](../../.scratch/k8s-feasibility/issues/03-gate-program-and-watch.md) · [工单 04](../../.scratch/k8s-feasibility/issues/04-deterministic-name-create-and-claim.md) · [工单 05](../../.scratch/k8s-feasibility/issues/05-relist-and-minimal-reconcile.md) · [工单 06](../../.scratch/k8s-feasibility/issues/06-optional-terminating-pod-scheduling.md) · [工单 07](../../.scratch/k8s-feasibility/issues/07-developer-rerun-cluster-setup.md)

## 环境与计时

- 2026-12-17，UTC−06:00。首次执行 `kind create` 为 06:53:28（`002/run.log`）。按开发者要求顺延两小时，**四小时预算从 08:53:28 开始，12:53:28 截止**。窗口前的实测保留实际时间，不扣减预算。复测不重置截止时间。
- 最后两轮[重建复测](#清理日志和登记脚本复测)为 20261217124756 和 20261217124903。12:50:29 完成重启校验，**12:50:32 已清理实验集群**，仅剩原有的 `kind`，见 `20261217124903/cleanup.log`。没有因预算到期而中断的项目。
- 预算内的运行日志未记录 WSL 或 Docker 服务中断，**两者故障占时各计 0 分钟**。029、101 和最后两轮的 `run.log` 显示，BusyBox 多架构[镜像导入](#镜像导入)失败后，脚本自动按平台导入成功。回退耗时计入建群，未单独计时。
- 环境和工具版本见 `002/run.log`。WSL2，Linux 6.6.87.2，linux/amd64，24 核，约 15.5 GiB，cgroup v2。`fs.inotify.max_user_instances` 保持 128。
- Docker 客户端和服务端 29.10.2，containerd 镜像存储。kind v0.33.0，节点镜像 `kindest/node:v1.37.0`，kubectl v1.37.4，Go 1.27.5，Node.js v24.14.1。
- 在专用 kind 集群和同名命名空间 `mini-ai-gate` 上测试。通过 Node 的 `status` 子资源登记 `nvidia.com/gpu` 的 `capacity`，轮询等待 kubelet 同步 `allocatable`。这种模拟方式不覆盖设备分配。
- 原始记录不入 Git。新实测使用未占用的至少三位数字，可用 `date +%Y%m%d%H%M%S` 按当前时间生成。复跑历史命令时替换原编号，离线核对和回放则沿用对应实测的编号。

## 条件 1 · 重建与模拟 GPU

**条件 1 通过。** 实现者在 `f512edd` 上完成 011、012 两轮重建，第二轮重复登记和重启后仍保持 4 和 2 个模拟 GPU。此后 `register_gpu` 从 `setup-gpu.sh` 移入 `gate.bash`。开发者在 `45b398c` 上完成 101，按工单 07 只复跑一轮。实现者随后在 `35b174c` 上[复测了两轮及重启](#清理日志和登记脚本复测)。

### 开发者复跑

2026-12-17 12:30:26–12:31:35（UTC−06:00），开发者按[工单 07](../../.scratch/k8s-feasibility/issues/07-developer-rerun-cluster-setup.md) 在专用配置下执行 `scripts/kind/test-cluster.sh 101`。原始记录在 `.local/reports/k8s-gate/101/`。其中 `run.log` 记录的集群声明和脚本共 23 个文件的 SHA-256 均与提交 `45b398c4db4d300cc5e521cf0944ce9b442cf5bd` 一致。

- `clean.sh` 删除旧集群的三个节点。101 的日志没有保存 `kind get clusters` 的输出。用 `git show 45b398c:scripts/kind/test-cluster.sh` 可核对当时的检查逻辑。查询失败或列表仍含 `mini-ai-gate` 都会终止复跑。日志显示 12:30:29 已开始建群，据此可知检查通过。对照 029 和 101 的 `nodes-initial.json`，三个节点的 UID 均已改变。
- 首次导入 BusyBox 时缺少镜像内容，脚本自动[按平台重新导入](#镜像导入)。三个节点都能按指定 digest 查到镜像，实验命名空间为 Active。
- `run.log` 中两个工作节点的 `capacity/allocatable` 从 `4/` 和 `2/` 同步为 `4/4` 和 `2/2`。只读校验输出三个 `OK`，日志末行显示 `Run 101 passed`。节点快照确认三个节点均 Ready，只有两个工作节点带平台 GPU 标签，控制面无 GPU 且带 NoSchedule 污点。
- 开发者确认复跑完成，未补手工命令，**判定条件 1 通过**。随后单独执行下方清理命令，在终端确认看到 `Deleted nodes`。这次收尾输出不在 101 的 `run.log` 中。

### 从零复跑

在 Git 仓库根目录用 Bash 执行。需要 Docker、kind、kubectl、Node.js、tar、sha256sum 和上述本地镜像。每次运行会删除并重建 `mini-ai-gate`，[建群脚本](../../scripts/kind/up.sh) 同时创建同名命名空间。以下命令只在子 Shell 中选择实验配置，不改默认配置。

开发者复跑只需执行下面一轮，保留集群供核对。

```bash
(
    set -euo pipefail
    mkdir -p .local
    export KUBECONFIG="$PWD/.local/k8s-gate.kubeconfig"
    if ! kubectl config current-context >/dev/null 2>&1; then
        kubectl config set current-context kind-mini-ai-gate
    fi
    scripts/kind/test-cluster.sh "$(date +%Y%m%d%H%M%S)"
)
```

[复测脚本](../../scripts/kind/test-cluster.sh) 每轮先清理集群，在 `run.log` 中记录 `kind get clusters` 的结果，确认 `mini-ai-gate` 不存在后再建群。

复核完整条件 1 时，第一轮通过后接着执行下面的第二轮。它会再次从零建群，重复登记并校验，核对两个工作节点容器的集群标签后重启它们，最后等到新心跳再校验。

```bash
KUBECONFIG="$PWD/.local/k8s-gate.kubeconfig" scripts/kind/test-cluster.sh "$(date +%Y%m%d%H%M%S)" --restart
```

核对完成且无需继续使用集群时，在仓库根目录执行以下命令。清理要求专用配置的当前 context 为 `kind-mini-ai-gate`。删除集群时 kind 会移除该 context，保留本地报告。此后再次清理会被脚本拒绝。

```bash
KUBECONFIG="$PWD/.local/k8s-gate.kubeconfig" scripts/kind/clean.sh
```

每次运行目录包含 `run.log` 和 `nodes-initial.json`。重启轮另有 `nodes-before-restart.json`、`nodes-after-restart.json`。日志记录 HEAD、脚本和声明的工作区状态及 SHA-256。只读校验对照每个工作节点的容器启动时间与 Ready 心跳时间。工作节点未就绪或心跳过旧时返回 2，重启步骤最多轮询 360 秒。心跳已更新但 GPU 数量不符时返回 1，保留失败现场。

### 镜像导入

本机的 `busybox:latest` 匹配 `busybox@sha256:850f8d5ddea5167d5818f023fbbf809d9dcffc9d3c844e597e26b27b401ab7d5`。运行 002 调试时，`kind load docker-image busybox:latest --name mini-ai-gate` 尝试导入所有架构，报 `ctr: content digest sha256:f889ba6e…: not found`。单独按平台导出后，节点上只有 amd64 清单的 digest，按原索引 digest 查询失败。

[建群脚本](../../scripts/kind/up.sh) 在首次验收 004、005 和开发者复跑 101 中均自动执行了同一回退步骤。用 `docker image save --platform linux/amd64` 导出本机平台的内容，从本地原镜像补回索引，逐节点用 `ctr -n k8s.io images import --local --platform linux/amd64 --base-name docker.io/library/busybox --digests -` 导入。三个节点内的 `crictl inspecti` 均能按完整的 `docker.io/library/busybox@sha256:850f8d5d…` 引用查询成功。没有手工补装或从网络拉取镜像。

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

### 清理日志和登记脚本复测

实现者用 `35b174cd761a55f2d85a93416150e5f01df47912` 复测。与 101 使用的 `45b398c` 相比，实验脚本只在 `test-cluster.sh` 增加了清理后查询命令和结果的输出。两份 `run.log` 中的 23 个文件摘要均与复测提交一致。两轮建群前的 `kind get clusters` 均只列出原有的 `kind`，两份 `nodes-initial.json` 中三个节点的 UID 均已改变。

| 实际命令 | 时间（UTC−06:00） | 结果 |
|---|---|---|
| `timeout --kill-after=5s 135s scripts/kind/test-cluster.sh 20261217124756` | 12:47:56–12:49:03 | 从零重建通过，工作节点为 4/4 和 2/2 |
| `timeout --kill-after=5s 150s scripts/kind/test-cluster.sh 20261217124903 --restart` | 12:49:03–12:50:29 | 重建通过，重复登记均返回 `patched (no change)`。容器重启后两个工作节点分别在 18:50:25 和 18:50:26 UTC 上报新心跳，仍为 4/4 和 2/2 |

第二轮的 `nodes-before-restart.json` 和 `nodes-after-restart.json` 中节点 UID 一致。12:50:32 清理完成，`20261217124903/cleanup.log` 记录了 `Deleted nodes` 和清理后仅剩的 `kind`。

以下离线检查针对本机原有的 `kind` 集群，验证日志确实保存了查询结果。两轮新记录均输出 `kind` 并退出 0。改用 `run=101` 时退出 1，可复现旧日志缺少列表的问题。

```bash
run=20261217124903
sed -n '/] kind get clusters$/,/^\[/p' ".local/reports/k8s-gate/$run/run.log" | grep -Fx kind
```

## 条件 2 · 扩展资源参与调度

**实现者实测通过。** 集群按单节点可用 GPU 数筛选节点，不保证 Best Fit。

### 命令与复跑

2026-12-17 用 `scripts/kind/test-cluster.sh 029` 重建并校验专用集群（09:15:05–09:16:12）。后续实验复用了该集群，运行 101 时已将其删除。若集群不存在，先按条件 1 的[从零复跑](#从零复跑)步骤执行一轮，保留集群。然后在仓库根目录执行下面的命令。

```bash
(
    set -euo pipefail
    export KUBECONFIG="$PWD/.local/k8s-gate.kubeconfig"
    scripts/kind/test-scheduling.sh "$(date +%Y%m%d%H%M%S)"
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

**实现者实测通过。** 复用 029 集群，实验开始时 `scripts/kind/verify.sh` 确认节点就绪，两个工作节点为 4/4 和 2/2。

**开发者复核通过。** 规格未规定“归属不符”与“正在删除”同时成立时的优先级。开发者接受实现采用的删除优先，此时报告 `Terminating`，同样不认领、不修改、不删除。

### 命令与复跑

在仓库根目录执行。复跑需换用未占用的运行编号，离线核对使用同一编号。

```bash
KUBECONFIG="$PWD/.local/k8s-gate.kubeconfig" scripts/kind/test-claim.sh 058
node scripts/kind/check-claim.mjs .local/reports/k8s-gate/058
KUBECONFIG=/dev/null go test -count=1 -v -run '^Test(CreateOrClaim|JobOwnership|ReleaseHold)$' ./internal/k8s
KUBECONFIG=/dev/null go test -count=1 -v -run '^Test(CreateOrClaimHTTP|GateIdentityArguments|JobName|WatchJobIdentity)$' ./cmd/k8s-gate
```

[实测脚本](../../scripts/kind/test-claim.sh)现场构建门禁程序。单次调用为 `k8s-gate claim TASK_ID ROUND`，限时 10 秒。门禁迁移后，`claim`、`release-hold` 和 `reconcile` 都要求规范小写 UUID v4 和正整数轮次，生成的 Job 名不超过 63 个字符。stdout 输出一行 JSON，创建或认领成功退出 0，冲突、终止中或无法确定退出 1。每次调用前后独立执行 `kubectl get jobs --field-selector metadata.name=... -o json`，不按归属过滤。[核对脚本](../../scripts/kind/check-claim.mjs)比较名称、数量、标签、UID、删除状态和冲突对象版本。

从运行 058 起，顶层 `statusCode`、`reason` 始终描述 POST。优先记录实际 HTTP 状态码，无响应时使用 API 错误携带的码，两者都没有时记 0。成功响应是 Job，`Created` 是门禁程序给出的成功原因。API 拒绝请求时保留其原因，如 `AlreadyExists` 或 `Forbidden`。只有前者触发 GET，读取失败时另附 `readError`。读取失败和其他无法判定对象归属的错误均返回 `Unknown`，不再创建。若标签不符且正在删除，同时命中两条规则，沿用删除优先的 `Terminating`，不认领、不修改、不删除。

### 实测与反例检查

054（10:24:48–10:25:05）从提交 `2a78e827359549efb5eddb1890c8cf77ab566fef` 执行。任务 ID 为 `9d58a71a-76d6-49c9-8144-74a9054e33b6`，名称为 `mini-ai-t<任务ID>-r<轮次>`。下表摘录门禁输出与对应快照。状态码取自实际 POST 响应，AlreadyExists 取自 API 错误原因，认领判定使用随后读取的对象。控制器可在创建响应与下一次读取间更新版本。

| 用例 / 轮次 | outcome | statusCode / reason | UID | 日志 resourceVersion | 调用前 → 后版本 |
|---|---|---|---|---|---|
| 不存在 / 1 | Created | 201 Created | `7c42b129-5464-4c5f-8310-db79a6184e37` | 8690 | 空 → 8692 |
| 响应丢失后重试 / 1 | Claimed | 409 AlreadyExists | `7c42b129-5464-4c5f-8310-db79a6184e37` | 8692 | 8692 → 8692 |
| 归属不符 / 2 | Conflict | 409 AlreadyExists | `1c30e3bd-5a6f-4dcf-a207-8c86bbafdad7` | 8707 | 8707 → 8707 |
| 终止中 / 3 | Terminating | 409 AlreadyExists | `6842b034-bf94-4834-9a7f-0eab6aaec473` | 8717 | 8717 → 8717 |

- 首次创建使用预装的 BusyBox digest。保留这个 Job，再次只传相同任务 ID 与轮次模拟响应丢失。每次调用后均只有一个同名 Job，认领前后三个标签吻合、UID 不变。未主动丢弃网络数据包。
- 第 2、3 轮用 `kubectl create -f` 预置暂停的 Job，等待 Suspended 条件成立。第 2 轮托管者为 `claim-control`，其余归属标签正确。门禁没有认领、修改或删除该对象。取证结束后由脚本单独清理对照对象。
- 第 3 轮用 `kubectl patch` 加入 `mini-ai-platform.io/gate-hold` 后执行 `kubectl delete --wait=false --cascade=background`。调用前后均有该标记和 `deletionTimestamp=2026-12-17T16:25:01Z`，即使归属吻合也未认领。随后 `k8s-gate release-hold TASK_ID 3 UID` 核对 UID、归属和删除状态后仅移除测试标记。`kubectl wait --for=delete` 成功，`released.json` 与本轮清理后的 `cleanup.json` 均为空列表。
- `054/fake.log` 中三种单标签不符或缺失均为 Conflict。网络中断、超时、非 AlreadyExists 的 409、同名读取失败（含 404）均为 Unknown，未据此重新创建。没有 HTTP 响应或 API 状态码时记 0，包括 fake 创建成功。无法确定时 UID 和版本留空。清理测试另验证拒绝替换对象、归属不符或未开始删除的对象，保留其他 finalizer。
- 原始记录包括 `run.log` 中的源码和二进制 SHA-256、各用例的 `*.log`、`*.before.json`、`*.after.json`、对照清单及创建响应、`held.json` 和清理结果。

### 评审与中断检查

- 初验 `scripts/kind/test-claim.sh 053`（10:19:16–10:19:35）四项分类与快照一致，但代码预设了 201、409。上表采用修复后的 054。两轮的源码哈希分别与 `40208e8`、`2a78e82` 一致，见 `052/source-audit.log`。
- 逐类移除表驱动用例，五次均报告对应类别缺失。用 Go overlay 模拟网络错误后再次创建，瞬时错误和超时用例均检测到多余 Job。对 054 的副本篡改对象数、UID、版本、结果、状态码、删除标记或清理结果，九次均被拒绝。见 `052/mutations.log` 和 `052/replay-054.log`。
- `scripts/kind/test-claim.sh 055`（10:26:00–10:26:18）在第 3 轮删除受阻时向该实验进程组发送 SIGINT。被中断的 POST 报告 `Unknown`、`0`、`TransportError`，脚本退出 1。退出处理调用门禁程序释放标记，随后确认实验命名空间没有 Job 或 Pod，节点校验仍通过。见 `055/terminating.log`、`055/cleanup.json` 和 `052/interrupt.log`。保留 029 集群供后续条件使用，默认 context 仍为 `kind-kind`。

### 独立评审后的网络故障与同名复测

058（10:47:34–10:48:01）使用提交 `b25673901c48f3b24a13b7cef7ed13cc578c303b`，脚本退出 0。任务 ID 为 `50982803-b4e2-4967-9bc7-ce6d23928871`。原始输出和快照见 `058/`，源码核对见 `056/source-check.log`。

- 仅给门禁进程使用的临时配置副本设置不可达代理 `http://127.0.0.1:0`，前后快照继续直连实验集群。请求超时，门禁退出 1，`network.log` 记录 `Unknown / 0 / Timeout`，UID 和版本为空。两个同名查询均为空。恢复正常连接后才显式执行创建。此次验证覆盖客户端无法连接，未中断控制面。057 的核对器只接受 `TransportError`，误拒绝了超时，修复后 053、054、057 均通过回放。
- 第 1 轮创建返回 201，版本 11023。重试返回 409、AlreadyExists、Claimed。重试前后各有一个同名 Job，版本均为 11026。数量只描述采样时刻，确认认领同一对象的依据是创建响应、重试日志和快照中的 UID 均为 `4fcfdbe1-c19b-4ccf-9196-de0b0f7d6eb5`。
- 第 2 轮为 409、AlreadyExists、Conflict，对象版本保持 11038。第 3 轮为 409、AlreadyExists、Terminating，版本 11047，前后均有测试标记和删除时间戳。释放标记后的同名查询及最终清理快照均为空。
- `058/fake.log` 中的内存 HTTP 测试验证冲突时只有一次 POST，没有 PUT、PATCH 或 DELETE。模拟 409 后读取 404 时输出 `"statusCode":409,"reason":"AlreadyExists","readError":{"statusCode":404,"reason":"NotFound"}`，结果为 Unknown。201 响应体截断时保留状态码并报告 Unknown、ResponseError。用 Go overlay 插入内容不变的 Update，原对象比较仍通过，新测试捕获 PUT，见 `056/green-mutations.log`。
- 059（10:48:27–10:48:34）用同一二进制和同样的临时代理，执行 `timeout --preserve-status -k 3s -s INT 2s k8s-gate claim TASK_ID 1`。门禁退出 1，`059/cancel.log` 记录 `Unknown / 0 / Canceled`。同名查询前后均为空，实验命名空间无 Job 或 Pod。

## 条件 4 · 观察变化

**实现者实测通过。** 复用 029 集群。运行 037（09:34:11–09:34:45）和评审修复后的 042（09:41:53–09:42:33）各收到 22 条通知。节点登记和可分配量先后改变，短 Job 完成后前台级联删除，同一 Pod 的 Pending、Running、Succeeded 和删除通知齐全。

前置条件为条件 1 通过且 informer 在运行。实验时实现者已在 011、012 完成条件 1 实测。每轮先核验节点，再等三个 informer 同步完成。

### 命令与复跑

在已有的实验集群上，从仓库根目录运行。单独观察时等待 stderr 显示 `watch ready`，以 Ctrl+C 停止。自动复跑时只需运行第二个命令，换用未占用的运行编号。

```bash
KUBECONFIG="$PWD/.local/k8s-gate.kubeconfig" go run ./cmd/k8s-gate watch
KUBECONFIG="$PWD/.local/k8s-gate.kubeconfig" scripts/kind/test-watch.sh 042
```

[门禁程序](../../cmd/k8s-gate/)使用 client-go v0.37.4，要求当前 context 及其引用的集群名均为 `kind-mini-ai-gate`。三个 informer 分别按 `mini-ai-platform.io/gpu-node=true` 监听 Node，按 `mini-ai-platform.io/managed-by=mini-ai-gate` 监听实验命名空间的 Job 和 Pod。stdout 只记录 watch 通知，跳过初始同步，不周期性重同步。时间为客户端记录通知的 UTC 时间。各资源流独立到达，跨流顺序按客户端记录时间解释。

根模块采用 client-go 要求的 `github.com/go-openapi/jsonpointer v1.0.0` 和 `golang.org/x/text v0.43.0`。两者进入 HTTP 契约测试依赖，`go list -deps` 核对 `cmd/platform` 未引用这两个外部模块或 Kubernetes 包，见 `043/deps.log`。契约与生成类型未改动。

[实测脚本](../../scripts/kind/test-watch.sh)构建并启动 `k8s-gate watch`，执行 `kubectl patch node mini-ai-gate-worker2 --subresource=status --type=merge` 两次，分别只将 GPU capacity 写为 3 和 2。每次看到对应的 allocatable 修改通知后再用 `kubectl get node` 取快照。随后用 `kubectl create -f` 提交带三项归属标签的短 Job，Pod 模板带相同标签，使用预装镜像执行 `sleep 5`。按日志触发 `kubectl get pods` 和 `kubectl get job`，成功后按本轮标签执行 `kubectl delete jobs --cascade=foreground`，删除后 `kubectl get jobs,pods` 确认本轮对象为空。

### 通知与快照

037 的 Job 为 `mini-ai-t6042ac07-d9ff-47ca-aa93-13413c1456c1-r1`，Pod 在该名称末尾加 `-cdfxq`。下表摘录 `watch.log`，时间保留毫秒。中间状态的 Node 版本取自补丁响应，稳定状态取自独立读取。Job 和 Pod 分别按 UID 核对，Pod 的属主 UID 指向所创建的 Job。

| UTC | 对象 | 通知 | resourceVersion | 关键字段 | 对照文件 |
|---|---|---|---|---|---|
| 15:34:19.567 | worker2 | MODIFIED | 3041 | capacity=3 allocatable=2 | patch-3.json |
| 15:34:21.104 | worker2 | MODIFIED | 3046 | capacity=3 allocatable=3 | gpu-3.json |
| 15:34:21.994 | worker2 | MODIFIED | 3048 | capacity=2 allocatable=3 | patch-2.json |
| 15:34:31.222 | worker2 | MODIFIED | 3064 | capacity=2 allocatable=2 | gpu-2.json |
| 15:34:36.109 | Job | ADDED | 3071 | active=0 succeeded=0 failed=0 | created.json |
| 15:34:36.115 | Pod | ADDED | 3072 | Pending，未绑定 | 初次通知 |
| 15:34:36.119 | Job | MODIFIED | 3074 | active=1 succeeded=0 failed=0 | 首次运行通知 |
| 15:34:36.126 | Pod | MODIFIED | 3077 | Pending，worker2 | Pending.json |
| 15:34:36.824 | Pod | MODIFIED | 3083 | Running，worker2 | Running.json |
| 15:34:37.120 | Job | MODIFIED | 3084 | active=1 succeeded=0 failed=0 | active.json |
| 15:34:43.945 | Pod | MODIFIED | 3099 | Succeeded，worker2 | Succeeded.json |
| 15:34:44.797 | Job | MODIFIED | 3102 | active=0 succeeded=0 failed=0 | 过渡通知 |
| 15:34:44.804 | Job | MODIFIED | 3104 | active=0 succeeded=1 failed=0 | succeeded.json |
| 15:34:45.361 | Pod | DELETED | 3108 | Succeeded，worker2 | deleted.json 为空列表 |
| 15:34:45.367 | Job | DELETED | 3109 | active=0 succeeded=1 failed=0 | deleted.json 为空列表 |

原始报告目录包含命令输出、源文件 SHA-256、`job.yaml`、`watch.log`、`watch.err` 和 JSON 快照。可用 `node scripts/kind/check-watch.mjs .local/reports/k8s-gate/037` 离线[核对](../../scripts/kind/check-watch.mjs)。核对器检查本轮目标节点、Job 和 Pod 的通知类型、版本是否重复、关键字段的变化顺序，再按 resourceVersion 逐份匹配已有快照。连续多条相同状态的通知可以有不同版本。快照只覆盖采样时刻，无法据此证明字段不变的每次更新均已送达。删除后的空列表只证明对象已消失，删除版本来自 watch。

### 反例检查

- 门禁程序未读取 Event 对象，未轮询对象状态。脚本仅读取本地日志等待通知，单步限时 60 秒。未使用 `kubectl -w`。036 回放时分别删去 GPU 生效、Job 运行、Pod Pending、Running 或任一删除通知，或篡改 Running 节点，核对均失败。
- 036 用临时配置验证，空 context、其他 context、同名 context 指向其他集群名均退出 1。初始同步未把已有节点记成新增。
- 038（09:35:44–09:35:49）在同一命名空间运行两个不带任务 ID 和轮次标签的对照 Job。两者都完成并删除。只有托管者为 `mini-ai-gate` 的 Job、Pod 产生通知，托管者为 `other` 的两者均未出现。详见 `038/filters.log` 和 `038/watch.log`。038 使用预构建的二进制，仅凭源码哈希无法确认其版本。下方复测改为当次构建并记录二进制哈希。

### 评审修复与复测

- 039、040 分别在写入 3 个 GPU 后和 Job 运行时向实验进程组发送 SIGINT。两轮均退出 1，恢复 4/4 和 2/2，命名空间内无残留 Job、Pod。见 `036/interrupt.log`。
- 早期脚本按托管者和任务 ID 清理，可能选中同一任务的其他轮次。现在从[短 Job 模板](../../deploy/kind/manifests/watch.yaml.tmpl)生成本轮清单，用全部三个标签选取对象。041 另建同任务第 2 轮 Job，第 1 轮清理后第 2 轮仍在，随后单独清除，见 `036/rounds-041.log`。
- 旧核对器在删除 Pod 新增通知、把 Running 通知改成 DELETED、篡改 Job 初始运行数时仍会通过。修复后执行 `scripts/kind/test-watch-replay.sh 042`，原始记录通过，上述三种情况以及缺少 3/3 通知、缺少 Pod 删除通知均被拒绝。见 `036/review-red.log` 和 `042/replay.log`。
- 042 从提交 `2208468365ddb7baeb66a0ed4bfc3d9a012eeb03` 执行。下表摘录关键状态及对应快照的 resourceVersion，省略部分字段不变的修改通知。037、042 的各份 `run.log` 所列文件 SHA-256 已分别与 `6d8611e`、`2208468` 核对，见 `036/final-tests.log`。

| 042 对象 | 状态与版本 |
|---|---|
| `mini-ai-gate-worker2` | 3/2（3980）→ 3/3（3989）→ 2/3（3992）→ 2/2（4009） |
| `mini-ai-t6681de48-9bf7-4fb4-a16c-6be2c2ed9eab-r1` | 新增（4016）→ 首次 active=1（4019，快照 4028）→ 三项计数全零（4045）→ succeeded=1 且快照 Complete=True（4047）→ 删除（4052） |
| 同一 Job 的 Pod，后缀 `-grcm4` | Pending（4017）→ 已绑定 worker2，仍 Pending（4022）→ Running（4027）→ Succeeded（4044）→ 删除（4051） |

`042/final-check.log` 确认节点校验通过，实验命名空间的 Job 和 Pod 合集为空。保留 029 集群供后续条件使用，默认 context 仍为 `kind-kind`。

### 独立评审后的复测

在仓库根目录用 Bash 顺序执行。下面记录实际编号，复跑请换成新编号，回放使用对应的已完成编号。

```bash
(
    set -euo pipefail
    export KUBECONFIG="$PWD/.local/k8s-gate.kubeconfig"
    scripts/kind/test-watch.sh 045
    scripts/kind/test-watch-controls.sh 046 labels
    scripts/kind/test-watch-controls.sh 047 interrupt-gpu
    scripts/kind/test-watch-controls.sh 048 interrupt-job
    scripts/kind/test-watch-replay.sh 045
)
```

- 044 人为将旧脚本的首次 Pod 读取推迟到 Running 通知之后，`Pending.json` 保存了 Running，回放退出 1。045（09:59:34–10:00:10）在 Succeeded 后用 `kubectl get --raw` 和 `resourceVersionMatch=Exact` 回读 Pod 新增版本 5806，快照仍为 Pending。Running、Succeeded、删除的版本为 5816、5830、5840。若历史版本不可读，实验会失败。
- 045–048 均现场构建，同一二进制先验证三种拒绝配置，再执行监听。四轮的二进制 SHA-256 均为 `ffa498cc70e4f31e173ce7a10024ce4cd80c38cde7c8ff8b9093223d0dfdf5d8`。这些运行使用提交前的工作区，`run.log` 和 `controls.log` 记录的源文件哈希与 `77d0293af4d779d2a50afc5a1501d0f8b75b970b` 一致，见 `043/source-audit.log`。
- [对照脚本](../../scripts/kind/test-watch-controls.sh)在 046 验证仅带正确托管者、缺少任务 ID 和轮次的 Job 及 Pod 仍能被观察，另一托管者的对象未进入日志。同任务第 2 轮在第 1 轮清理后仍存在，随后单独清理。047、048 分别在写入 3 个 GPU 后和 Job 运行时中断，受测脚本退出 1，节点恢复 4/4 和 2/2，未遗留本轮对象。
- 037、041、042、045、046 的[回放](../../scripts/kind/test-watch-replay.sh)均接受原始记录，并拒绝八种篡改。其中三种在修复前会漏过，分别是未采样时刻的 Job 失败数错误、初始 Pod 节点错误、插入多余的 Node 删除通知。详见 `043/red-replay.log` 和 `043/replay-*.log`。
- [门禁测试](../../internal/k8s/watch_test.go)用内存流单独验证了 410 Expired 后需要重新列举时报告断流，以及关闭时保留输出错误。真实集群实测期间没有主动注入断流。

## 条件 5 · 重新列举与最小对账

**实现者实测通过。** 复用 029 集群，条件 3、4 已实测。运行 063（11:26:28–11:27:13）中，重启后的门禁程序识别了全部停机变化。空列表和连接超时都只得到四条 `Unknown`，恢复连接后分类与首次对账相同。

**开发者判定通过。** 开发者接受以下两项取舍。

- **空列表一律记为 `Unknown`**：按托管者标签列举为空时不报告 Missing，落实“一次空列表不足以证明可以归还额度”。代价是平台 Job 被外部全部删除时，对账也不会报告集群缺失。
- **故障注入范围**：集群实测只覆盖客户端无法连接（不可达代理）。410 Expired 和 503 只在 fake clientset 中注入，未暂停控制面。

### 命令与复跑

在仓库根目录执行。需要已通过校验的专用集群，且实验命名空间没有带门禁托管者标签的 Job，以便实测空列表。复跑选择未使用的运行编号，离线核对时使用相同编号。

```bash
KUBECONFIG="$PWD/.local/k8s-gate.kubeconfig" scripts/kind/test-reconcile.sh 064
node scripts/kind/check-reconcile.mjs .local/reports/k8s-gate/064
KUBECONFIG="$PWD/.local/k8s-gate.kubeconfig" scripts/kind/test-reconcile-replay.sh 064
KUBECONFIG=/dev/null go test -count=1 -v -run ^TestReconcile ./internal/k8s
```

[实测脚本](../../scripts/kind/test-reconcile.sh)现场构建门禁程序，保存 `expected.json`。单独对账使用 `k8s-gate reconcile EXPECTED.json`。预期文件是 JSON 数组，每项如 `{"taskID":"872bcaf9-e8a7-4214-8537-a5aabc290d61","round":1,"name":"mini-ai-t872bcaf9-e8a7-4214-8537-a5aabc290d61-r1","state":"Running"}`。名称必须与任务 ID、轮次相符且唯一。预期状态可取 `Running`、`Succeeded` 或 `Failed`。

每次调用在 `mini-ai-gate` 命名空间按 `mini-ai-platform.io/managed-by=mini-ai-gate` 发起一次无分页限制的 LIST，超时 10 秒。标准输出为一份 JSON 报告，成功列举时包含列表版本。脚本另用 `kubectl get jobs -l … -o json` 保存独立快照。[离线核对脚本](../../scripts/kind/check-reconcile.mjs)逐项比较预期、快照、报告和操作顺序，并检查每个预期 Job 在停机前的 ADDED 通知、Job 完成和创建时间及清理结果。

- **空列表**指按托管者标签列举的结果为空。按规格条件 5 的反例约束，此时所有预期项为 Unknown，列举成功退出 0。若只列出不在预期中的托管 Job，列表非空，按分类表分别报告预期身份 Missing 和实际对象 Extra。列举失败或结果带续页标记时，全部预期项为 Unknown，错误写入标准错误并退出 1。
- **身份**由名称和三个归属标签共同确定。同名而任务 ID 或轮次不符时，预期身份记为 Missing，实际对象记为 Extra。两行均标记 `ownershipMismatch=true`。Missing 仅表示本次托管列表中缺少预期身份，不能据此断言名称可用或归还额度。
- **状态**以 Complete 或 Failed 条件为真确认终态。仅有 SuccessCriteriaMet 或 FailureTarget 时不提前确认终态。未达终态且已有删除时间戳的 Job 记为 Terminating，与预期 Running 比较得到 Mismatch。其余 Job 按 `status.active` 是否大于零记为 Running 或 Inactive。Terminating 和 Inactive 仅用作实际状态。

若条件 3 未通过，在运行编号后附加 `--kubectl`。该方式用 kubectl 预置全部 Job，不调用 `claim`，结果仅作路线 S 的只读观察证据。

### 运行 063 的停机操作及结果

任务 ID 为 `65c1223f-a87d-4c14-9845-c9b547e102b7`，表中以名称末尾的轮次代指 Job。门禁 `watch` 在 11:26:36 就绪，`claim` 创建第 4 轮短 Job，另用 [Job 模板](../../deploy/kind/manifests/reconcile.yaml.tmpl)创建第 1–3 轮。第 4 轮在停机前成功，保留作为终态对照。11:26:45.175 确认监听进程退出，11:26:52.561 用新进程执行 `reconcile`。下表摘自 `operations.log`、`baseline.json`、`before.json` 和 `restart.json`，重启后列表版本为 15278。

| 轮次 | 停机期间操作（UTC−06:00） | 本地预期 | 列举状态 | Job 版本，停机前 → 重启时 | 分类 |
|---|---|---|---|---|---|
| r1 | 11:26:45.176 用 `kubectl exec` 创建完成标记，11:26:47.813 确认 Complete | Running | Succeeded | 15193 → 15249 | Mismatch，状态不一致 |
| r2 | 11:26:47.814 用 `kubectl delete jobs` 前台级联删除 | Running | 无 | 15210 → 无 | Missing，集群缺失 |
| r3 | 11:26:52.202 保留运行中的 Job | Running | Running | 15223 → 15223 | Match，一致 |
| r4 | 保留已成功的对照 | Succeeded | Succeeded | 15237 → 15237 | Match，一致 |
| r5 | 11:26:50.968 用 `kubectl create -f -` 新建带托管者标签的 Job | 无 | Running | 无 → 15278 | Extra，集群多出 |

### 反例检查与原始证据

- `watch.log` 与 `baseline.json` 记录停机前的四个对象。重新列举得到 r1、r3、r4、r5，r1 的 UID 保持不变。`before.json`、`after.json`、`restored.json` 中四个对象的 UID 和版本逐一相同。创建、触发完成、删除均在对账之外。`fake.log` 验证对账只向 Job API 发起一次按托管者过滤的完整列举，无写请求。
- 准备对象之前，`initial.json` 为空，`empty.json` 记录列表版本 15165、四条 Unknown。11:26:52.866 只给门禁进程的临时配置副本设置不可达代理 `http://127.0.0.1:0`。`offline.err` 记录 Job 列举请求 `context deadline exceeded`，退出 1，`offline.json` 四条全为 Unknown，两次均无 Missing。未暂停控制面。
- 11:27:03.513 恢复直连，`recovered.json` 列表版本 15295，仍为 `Mismatch Missing Match Match Extra`。`run.log` 记录节点校验通过，两个工作节点为 4/4 和 2/2。脚本按本轮名称与三个归属标签清理，`cleanup.json` 中没有本轮 Job 或 Pod。保留 029 集群供后续工单使用。
- 060（11:18:54–11:19:41）完成全部集群操作，离线核对未能解析 GNU date 使用逗号分隔的小数秒，脚本退出 1。修正时间解析后原始记录回放通过，061（11:19:56–11:20:46）完整复跑退出 0。重启及恢复后列表版本为 14418、14435，分类与 063 相同。
- 062（11:25:36–11:26:22）执行 `KUBECONFIG="$PWD/.local/k8s-gate.kubeconfig" scripts/kind/test-reconcile.sh 062 --kubectl`，只用 kubectl 准备对象。两次列表版本为 15080、15096，分类与 063 相同。连接超时与初始空列表均为四条 Unknown。节点校验及清理通过。060–063 的原始证据保存在本地同编号目录。

### 运行 064 的复测

- 11:41:12–11:42:01 从干净工作区复跑，退出 0。`064/run.log` 记录输入文件的 Git 状态（无变动时无输出）、16 个文件的 SHA-256 和门禁二进制的 SHA-256。逐项核对源码并用 `go build -buildvcs=false` 重建门禁，摘要均相同。
- 11:41:30.806 监听停止，11:41:39.395 重新列举。首次和恢复后的列表版本分别为 16835、16851，分类均为 `Mismatch Missing Match Match Extra`。初始空列表和不可达代理导致的超时均得到四条 Unknown。节点校验通过，`064/cleanup.json` 中没有本轮 Job 或 Pod。
- [回放测试](../../scripts/kind/test-reconcile-replay.sh)接受 060–064 的完整记录。每轮在临时副本中依次删掉 r1、r2、r3 或 r4 的 Job ADDED 通知，20 个反例全部被拒绝。
- `064/fake.log` 另验证了同名归属冲突、删除中与过渡条件的分类，以及 410 Expired、503 ServiceUnavailable 两种列举错误。两种 API 错误均由 fake clientset 注入，未在集群端注入。

### 补充证据 · 终止期调度失败

**补充实验未通过。** 旧 Pod 在终止期间仍为 Running 时，新 Pod 因 GPU 不足无法调度。旧 Pod 进入 Failed 后，新 Pod 在旧 Pod 的 DELETED 通知之前就绑定了节点，触发规格中的反例。条件 5 仍以工单 05 的重新列举与最小对账为准。

**开发者判定保持“未通过”，并补充两点。**

- **不成立的是规格的假设**。实验条件齐全，门禁程序与核对器均按预期工作。规格假设新 Pod 在旧 Pod 的删除通知之后才被调度，实测中调度器在旧 Pod 进入 Failed 时即释放 GPU，新旧 Pod 从未同时运行。
- **对路线 K 的影响**。集群释放 GPU 早于旧 Pod 的删除通知。平台若在删除通知或对账确认后才归还额度，会晚于集群释放，不会超发额度。平台不能把“Pod 对象仍存在”当作“GPU 仍被占用”的依据。

开始前在终端核对预算，11:45:00 距截止还有 68 分 28 秒。该读数未单独保存。可从首轮 `065/run.log` 复核，11:49:04 启动时还剩 64 分 24 秒。复用 029 集群，节点校验通过，实验命名空间为空。

在仓库根目录用 Bash 复跑，按当前时间生成新编号。确认提前绑定时实测和离线核对均退出 2。若只复核已有记录，可直接设置 `run=068` 并跳过实测命令。

```bash
run=$(date +%Y%m%d%H%M%S)
KUBECONFIG="$PWD/.local/k8s-gate.kubeconfig" scripts/kind/test-terminating.sh "$run"
node scripts/kind/check-terminating.mjs ".local/reports/k8s-gate/$run"
KUBECONFIG="$PWD/.local/k8s-gate.kubeconfig" scripts/kind/test-terminating-replay.sh "$run"
```

[实测脚本](../../scripts/kind/test-terminating.sh)从[同一清单](../../deploy/kind/manifests/terminating.yaml.tmpl)创建两轮 Job，均申请 4 个模拟 GPU。旧 Pod 运行后，脚本用 `--cascade=foreground --wait=false` 删除整个旧 Job，门禁首次观察到旧 Pod 带删除时间戳就提交第二轮。容器捕获 SIGTERM 后继续运行，只有第二轮在取证完成后收到结束标记。两轮 Job 均按本次名称和归属标签清理。

以下为 2026-12-17 的本地时间（UTC−06:00）。Pod 行按同一 informer 的 `watch.log` 接收顺序列出，括号内为 resourceVersion。提交时间取自 `run.log`，信号时间取自 `old.log`。

| 观察 | 065（11:49:04–11:50:23） | 066（11:52:20–11:53:36） | 067（11:59:10–12:00:26） | 068（12:14:08–12:15:21） |
|---|---|---|---|---|
| 旧 Pod 首次带删除时间戳，仍为 Running | 11:49:16.876（17620） | 11:52:29.760（17982） | 11:59:19.458（18690） | 12:14:16.608（20190） |
| 提交新 Job | 11:49:16.971 | 11:52:29.856 | 11:59:19.551 | 12:14:16.705 |
| 新 Pod Pending，PodScheduled=False | 11:49:17.187（17626） | 11:52:30.130（17990） | 11:59:19.732（18699） | 12:14:16.886（20197） |
| 旧容器记录 SIGTERM | 11:49:17.476 | 11:52:30.185 | 11:59:20.104 | 12:14:17.245 |
| 旧 Pod 进入 Failed | 11:50:18.247（17732） | 11:53:31.304（18090） | 12:00:21.321（18798） | 12:15:18.318（20297） |
| 新 Pod 首次绑定，PodScheduled=True | 11:50:18.251（17733） | 11:53:31.308（18091） | 12:00:21.325（18799） | 12:15:18.321（20298） |
| 新 Pod 进入 Running | 11:50:18.910（17741） | 11:53:31.963（18099） | 12:00:22.034（18807） | 12:15:19.023（20306） |
| 门禁收到旧 Pod 的 DELETED | 11:50:19.160（17743） | 11:53:32.126（18102） | 12:00:22.130（18809） | 12:15:19.032（20308） |

- **终止宽限期**。首次观察到的 `deletionTimestamp` 值是宽限期截止时间，分别为 11:50:16、11:53:29、12:00:19、12:15:16。`blocked.json` 中旧 Pod 的删除宽限期均为 60 秒。`terminal.json` 按首个 Failed 版本回读，容器分别在 11:50:18、11:53:31、12:00:21、12:15:18 结束，退出码均为 137。
- **失败原因**。`failure.json` 保存了新 Pod 的 FailedScheduling Event。随后读取的 `blocked.json` 同时包含仍在 Running 的旧 Pod 和尚未绑定的新 Pod。新 Pod 的 Unschedulable 条件和 Event 均含 `2 Insufficient nvidia.com/gpu`，另一个节点为带污点的控制面。`events.json` 中同一 Pod UID 的 FailedScheduling → Scheduled 时间分别为 11:49:17 → 11:50:18、11:52:30 → 11:53:31、11:59:19 → 12:00:21、12:14:16 → 12:15:18。Event 只解释原因，状态取自 Pod。
- **反例**。新 Pod 首次绑定到 `mini-ai-gate-worker`，分别早于旧 Pod 删除通知约 0.91、0.82、0.80、0.71 秒。`binding.json` 用 `resourceVersionMatch=Exact` 回读首次绑定版本，四次均同时看到已 Failed 的旧 Pod 和已绑定的新 Pod。`running.json` 中新 Pod 的 UID 与失败时相同，未出现替换 Pod。`cleanup.json` 均为空列表，保留 029 集群供后续实验使用。
- **复核**。[离线核对](../../scripts/kind/check-terminating.mjs)对四次原始记录均输出 `FAIL` 并退出 2，表示已确认提前绑定。符合规格顺序时输出 `PASS` 并退出 0。证据缺失或矛盾时核对报错，不能据此判为通过。
- **回放测试**。[回放脚本](../../scripts/kind/test-terminating-replay.sh)对每轮记录的临时副本均拒绝了 13 种损坏记录。另模拟了两种顺序，直接绑定且旧 Pod 仍存在时判为提前绑定，先删除旧 Pod 再绑定时判为通过。两种模拟仅用于测试核对脚本。

#### 实测版本与 065 的历史查询

每轮 `run.log` 都保存了 16 个输入文件的 SHA-256。065–067 使用提交前的工作区，当时未记录 Git 状态和二进制摘要。以下按文件摘要与仓库历史逐项比对，提交标题可用 `git log --format=%s -- scripts/kind/test-terminating.sh` 查找。

- 065 的实测脚本及核对脚本未找到对应的已提交版本，另外 14 个输入与 066 相同。原脚本因顺序断言失败退出 1。
- 066 和 067 均由脚本自动取证。全部输入分别匹配 `feat(gate): 验证终止期 GPU 调度并记录旧 Pod 删除前绑定的反例` 和 `fix(gate): 捕获直接绑定并核对终止期通知与同版本快照`。
- 068 从 `fix(gate): 补测终止期调度通过路径并完善运行溯源与超时诊断` 提交后的干净工作区执行。`git status --porcelain` 对输入文件无输出，16 份摘要全部匹配。另用 `go build -buildvcs=false` 重建门禁，二进制 SHA-256 与 `068/run.log` 一致。

065 在 11:51:48 按首个绑定版本 17733 补取 `065/binding.json`。下列命令还原当时的只读查询。该历史版本现已返回 `Expired`，复核 065 请使用保留的快照和上面的离线命令。新实验自动读取当轮版本。

```bash
(
    set -eu
    export KUBECONFIG="$PWD/.local/k8s-gate.kubeconfig"
    source scripts/kind/gate.bash
    gate_tmp=$(mktemp -d)
    trap 'rm -rf "$gate_tmp"' EXIT
    use_gate_credentials "$gate_tmp"
    selector='mini-ai-platform.io/managed-by=mini-ai-gate,mini-ai-platform.io/task-id=27570f68-73a6-41bc-9e33-2c83157511b2'
    query=$(node -p 'new URLSearchParams({labelSelector:process.argv[1],resourceVersion:"17733",resourceVersionMatch:"Exact"}).toString()' "$selector")
    gate_kubectl get --raw "/api/v1/namespaces/$cluster/pods?$query"
)
```

## 未验证项

本实验使用独立门禁程序和模拟 GPU，未使用设备插件或真实 GPU。按[需求 §5](../requirements.md#5-深入方向--optional)，还缺以下验证。

- **REQ-021** 的平台集成尚未验证，包括区分平台放行与 Pod 运行、结果回写、取消或失败后的状态收敛、重启后的写侧对账和额度只归还一次。条件 5 只验证只读分类。
- 本次未进行 **REQ-022** 的参数扫描，尚未比较不同负载下启用节点保护策略前后的平均等待时长和最大等待时长，也未评估策略的代价。
