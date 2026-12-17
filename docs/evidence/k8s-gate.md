# Kubernetes 可行性实验

[规格与判定口径](../../.scratch/k8s-feasibility/spec.md) · [工单 01](../../.scratch/k8s-feasibility/issues/01-gate-cluster-and-simulated-gpu.md)

## 环境与计时

- 2026-12-17，芝加哥时间（UTC−06:00）。首次执行 `kind create` 为 06:53:28（运行 002）。按开发者要求顺延两小时，**四小时预算从 08:53:28 开始，12:53:28 截止**。日志使用实际时间，重建不重置预算。
- WSL2，Linux 6.6.87.2，linux/amd64，24 核，约 15.5 GiB，cgroup v2。`fs.inotify.max_user_instances` 保持 128。
- Docker 客户端和服务端 29.10.2，containerd 镜像存储。kind v0.33.0，节点镜像 `kindest/node:v1.37.0`，kubectl v1.37.4，Go 1.27.5，Node.js v24.14.1。
- 在专用 kind 集群和同名命名空间 `mini-ai-gate` 上测试。仅向 Node 的 `status.capacity` 合并写入 `nvidia.com/gpu`，轮询等待 kubelet 同步 `allocatable`。没有使用真实 GPU 或设备插件。
- 原始记录在本地 `.local/reports/k8s-gate/<运行编号>/`，不入 Git。

## 条件 1 · 重建与模拟 GPU

**通过**。首次验收和评审后的复测各完成两轮重建。重复登记没有改变数量，重启两个工作节点后分别保持 4 和 2 个模拟 GPU。

### 从零复跑一轮

在仓库根目录用 Bash 执行。需要上述工具、tar、可访问的 Docker 和本机已有的节点镜像与 BusyBox。以下命令在子 Shell 内使用独立配置，首次只设置 context 名。清理会删除 `mini-ai-gate` 及其中的所有对象，随后保留这个名称供下一次建群。原有的 `kind` 集群不参与。

```bash
(
    set -euo pipefail
    export KUBECONFIG="$PWD/.local/k8s-gate.kubeconfig"
    run=".local/reports/k8s-gate/$(date +%Y%m%d-%H%M%S)"
    mkdir -p "$run"
    if [[ ! -e $KUBECONFIG ]]; then
        kubectl config set current-context kind-mini-ai-gate
    fi
    for action in clean up setup-gpu verify; do
        echo "$(date -Is) $action" | tee -a "$run/run.log"
        "scripts/kind/$action.sh" 2>&1 | tee -a "$run/run.log"
    done
    kubectl --context kind-mini-ai-gate get nodes -o json > "$run/nodes.json"
)
```

单独操作时，在同一个 Shell 内先执行 `export KUBECONFIG="$PWD/.local/k8s-gate.kubeconfig"`。如需销毁集群，执行 `scripts/kind/clean.sh`。

### 镜像导入

本机的 `busybox:latest` 匹配 `busybox@sha256:850f8d5ddea5167d5818f023fbbf809d9dcffc9d3c844e597e26b27b401ab7d5`。运行 002 调试时，`kind load docker-image busybox:latest --name mini-ai-gate` 尝试导入所有架构，报 `ctr: content digest sha256:f889ba6e…: not found`。单独按平台导出后，节点上只有 amd64 清单的 digest，按原索引 digest 查询失败。

[建群脚本](../../scripts/kind/up.sh) 在两轮验收中都自动执行了同一回退步骤。用 `docker image save --platform linux/amd64` 导出本机平台的内容，从本地原镜像补回索引，逐节点用 `ctr -n k8s.io images import --local --platform linux/amd64 --base-name docker.io/library/busybox --digests -` 导入。三个节点内的 `crictl inspecti` 均能按完整的 `docker.io/library/busybox@sha256:850f8d5d…` 引用查询成功。没有手工补装或从网络拉取镜像。

### 运行记录

每轮均依次执行 `scripts/kind/clean.sh`、`scripts/kind/up.sh`、`scripts/kind/setup-gpu.sh`、`scripts/kind/verify.sh`。运行目录中的 `run.log` 保存完整命令输出，`nodes-*.log` 保存 `kubectl --context kind-mini-ai-gate get nodes -o json` 的快照。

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

## 条件 2 · 扩展资源参与调度

**未确认**。未提交调度实验的 Job。

## 条件 3 · 确定名称与同名处理

**未确认**。未运行创建与认领用例。

## 条件 4 · 观察变化

**未确认**。未采集 informer 的 watch 通知。

## 条件 5 · 重新列举与最小对账

**未确认**。未运行停机、重新列举与对账实验。

## 未验证项

开发者独立复跑见工单 07，尚未执行。设备分配、真实 GPU、终止期调度和平台集成均未验证。本记录不作 K/S 路线判定。
