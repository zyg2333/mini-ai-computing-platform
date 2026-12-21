# Kubernetes 设计说明

本文回答 [REQ-008](requirements.md#2-题目要求--must) 的五个问题，并给出一份可以直接执行的独立 Job YAML（见第 1 问）。Job 映射已在 `internal/jobmanifest` 实现。平台的 Kubernetes 执行模式（REQ-021）已支持在本机启动，派发、状态监听、结果回写和取消清理已有[平台实测](evidence/k8s-dispatch.md)，[重启实测](evidence/k8s-reconcile.md)覆盖了数据库状态注入后的同名认领、已记录 UID 的 Job 在停机期间成功结束的情形，以及 Job 被外部删除后由用户取消恢复。约束性规则见[架构 §6](architecture.md#6-kubernetes-执行模式)，选择该模式的理由见 [ADR-0001](adr/0001-kubernetes-execution-mode.md)，实测记录见[Kubernetes 可行性验证证据](evidence/k8s-gate.md)和[Job 集群实验证据](evidence/k8s-design.md)。

## 摘要

离线 Job 映射已在 `internal/jobmanifest` 实现，独立 Job YAML 见[独立示例](#独立示例)。平台已能按额度放行任务、创建或认领托管 Job、持久化执行信息，并在 Job 成功或失败后归还额度。已放行任务的取消先进入“取消中”，确认集群清理完成后才归还额度。平台实测和早期独立原型的证据分开标注。

1. **[任务如何映射为 Job 字段](#1-任务如何映射为-job-字段)**：`jobmanifest.NewJob` 为纯函数，按任务 ID 与执行轮次（本期恒为 1）生成确定性名称 `mini-ai-t<任务ID>-r<执行轮次>` 和归属标签，将申请 GPU 数相等写入单容器的 `nvidia.com/gpu` 请求与上限，任务名仅写进 Job 注解展示且不参与身份判定。清单不重试、不指定节点，演示时按运行秒数参数 `N`（默认 60 秒）执行 `sleep N` 并设 `activeDeadlineSeconds = N + 60`，托管 Job 比[独立示例](#独立示例)多出托管者标签和删除保护 finalizer。提交序号、提交时间、状态、排队原因和放置节点不映射。
2. **[如何声明 GPU，集群如何分配节点和设备](#2-如何声明-gpu集群如何分配节点和设备)**：容器在 `requests` 与 `limits` 中相等声明整数扩展资源 `nvidia.com/gpu`（不可超卖），并通过 `nodeSelector` 限定平台 GPU 节点。`kube-scheduler` 按标签、污点与单节点剩余 `allocatable` 过滤，经打分插件选定并绑定节点（不保证 Best Fit，默认打分是否考虑 GPU 未核实）；真实 GPU 环境中再由 `kubelet` 和 device plugin 分配具体设备。本期 kind 实验仅登记模拟 GPU 数量、不含 device plugin，只验证按数量调度。
3. **[Pod 长时间 Pending 时如何定位原因](#3-pod-长时间-pending-时如何定位原因)**：先按 `spec.nodeName` 与 `PodScheduled` 区分“尚未调度”和“已绑定节点但容器未启动”。尚未调度时查 `FailedScheduling` 事件及节点标签、污点与 GPU 已分配量，常见原因为单节点空闲 GPU 不足（含集群侧资源碎片或终止中 Pod 仍在宽限期内占用 GPU）、标签不匹配或未容忍污点；已绑定节点仍 Pending 时查容器等待原因（如镜像拉取或容器创建受阻）。若持续 Pending，计入 Pending 的截止时间到期后 Job 以 `DeadlineExceeded` 失败，平台确认失败后归还额度。
4. **[平台如何获取任务在 Kubernetes 中的实际运行状态](#4-平台如何获取任务在-kubernetes-中的实际运行状态)**：平台用 informer 按托管者标签监听 Job 和 Pod，按 GPU 节点标签监听 Node 可分配量。核对 Job 身份和 Pod 的控制器 UID 后，平台记录执行进展，区分已放行、Pod Pending 和实际运行。Job 确认成功或失败后，平台保存结果并归还额度，事务提交后再移除删除保护。
5. **[平台的模拟调度逻辑与 kube-scheduler 各自负责什么](#5-平台的模拟调度逻辑与-kube-scheduler-各自负责什么)**：模拟模式下平台自行排队、选节点（默认 Best Fit）并维护槽位；Kubernetes 模式下平台沿用队列规则，按“申请 GPU 数不超过最大单节点容量，且已放行额度加本次申请不超过合格节点的可分配总量”决定放行并维护额度，选节点与绑定交给 `kube-scheduler`，真实 GPU 设备分配由 `kubelet` 和 device plugin 负责。因平台不跟踪各节点空闲量，已放行任务的 Pod 仍可能因集群侧资源碎片 Pending；等待时间计入 Job 的截止时间，平台在 Job 确认失败后归还额度。

```mermaid
flowchart TD
    subgraph Platform["平台（Kubernetes 执行模式）"]
        Queue["队列与按额度放行"] --> Manifest["按映射生成托管 Job"]
        Cancel["记录取消意图，保留额度"]
        Observe["核对归属并记录执行进展"]
        Sync["回写结果并归还额度"] -- "重查队列" --> Queue
    end

    subgraph Cluster["Kubernetes 集群"]
        APIServer["API Server 与 Job 控制器"] --> Scheduler["kube-scheduler：选择节点并绑定"]
        Scheduler --> Device["kubelet 与 device plugin：真实 GPU 环境中分配设备"]
        Device -.- Note["注：本期 kind 实验只登记 GPU 数量、没有 device plugin，只验证按数量调度"]
    end

    Manifest -- "派发托管 Job" --> APIServer
    APIServer -- "监听 Job 和 Pod" --> Observe
    Observe -- "确认 Job 成功或失败" --> Sync
    Cancel -- "前台级联删除 Job，移除删除保护" --> APIServer
    APIServer -- "直接列举确认对象消失且创建已返回" --> Sync
```

## 0. 读法与环境

**编号。** 摘要之后的正文是设计与实验记录，保留开发阶段编号和实验运行编号。“门禁”指 Kubernetes 可行性验证，06 是 Job 映射设计阶段，08K 和 09K 分别是平台派发、回写与取消阶段和重启对账阶段。各阶段独立编排运行编号。同一编号可能对应不同实验，查原始输出时要同时核对证据类别和运行编号。

**环境。** 所有实测都在门禁的专用 kind 集群上完成：kind v0.33.0，节点镜像 `kindest/node:v1.37.0`，kubectl v1.37.4。集群有一个带 NoSchedule 污点的控制面节点，以及两个带 `mini-ai-platform.io/gpu-node=true` 标签的工作节点。两个工作节点通过 Node 的 `status` 子资源分别登记 4 个和 2 个 `nvidia.com/gpu`，等 kubelet 同步到 `allocatable`。

**适用边界。** 这种模拟 GPU 只让集群按数量调度，没有 device plugin，也没有真实设备。门禁使用独立原型，08K 使用平台进程。两者都不能证明真实 GPU 可用。

**证据类别。** 五个问题末尾各有一行“证据”，取值为下列一类或多类并列。

| 类别 | 含义 |
|---|---|
| 门禁原型实测（运行编号） | 门禁程序或脚本在 kind 集群上实测过。编号可在[门禁证据](evidence/k8s-gate.md)中查到，原始输出在本地 `.local/reports/k8s-gate/<运行编号>/` |
| 06 kind 实测（运行编号） | 本阶段用金标准的提交副本在 kind 上实测。编号与复跑命令见[实验证据](evidence/k8s-design.md)，原始输出在本地 `.local/reports/k8s-design/<运行编号>/` |
| 金标准测试 | `make check` 中的离线测试：映射输出与人工审核的金标准逐字节比较，并用不调用映射代码的独立解析逐项断言 |
| 08K 平台实测 | [通过 HTTP 驱动平台并独立观察集群](evidence/k8s-dispatch.md)，原始输出在本地 `.local/reports/k8s-dispatch/<运行编号>/` |
| 09K 重启实测 | [平台重启对账与外部删除后的取消恢复](evidence/k8s-reconcile.md)，原始输出在本地 `.local/reports/k8s-reconcile/<运行编号>/` |
| 未验证（原因及后续阶段） | 有明确说法但还没有证据，写明原因和由哪个阶段补上 |

**样例编号。** 06 的三份 [Job 金标准](../internal/jobmanifest/testdata/)中，S1 是独立 Job，S2 是托管 Job，S3 是任务名为 `no` 的托管 Job，用于核对 YAML 字符串解析。

06 的 kind 实验 1、3 用 S1 分别核实截止时间计入 Pending 和 5 秒终止宽限。实验 2 用 S2 核实 TTL 与删除保护，由实验脚本移除保护。08K 另行观察了平台回写及移除保护的过程。

本文不把 YAML、离线测试或模拟客户端的结果写成集群执行已通过（[需求 §5](requirements.md#5-深入方向--optional)）。

## 1. 任务如何映射为 Job 字段

**映射入口。** `jobmanifest.NewJob` 接收任务事实、映射参数和形态，返回 Job 对象，`jobmanifest.MarshalYAML` 把它序列化为 YAML。名称和三个归属标签由 `jobmanifest.NewIdentity` 单独给出。映射只依赖显式输入，不写时间戳、不加随机后缀，同样的输入总是得到逐字节相同的 YAML。

**输入。** 任务事实有四项：任务 ID、执行轮次、申请 GPU 数和任务名。映射参数有五项，平台默认值为：托管者 `mini-ai-platform`、命名空间 `mini-ai-platform`、运行秒数 60、门禁预装的 BusyBox digest、拉取策略 `Never`。任一输入不合法时，映射只返回错误，不输出清单：

- 任务 ID 必须是小写的规范 UUID v4（RFC 4122 变体），执行轮次、申请 GPU 数和运行秒数都至少为 1，运行秒数加 60 不能溢出；
- 镜像引用和任务名不能为空，拉取策略只能是 `Always`、`IfNotPresent` 或 `Never`；
- 生成的名称须符合 DNS-1123 且不超过 63 个字符，托管者须是合法的标签值，命名空间须是合法的 DNS-1123 标签。

映射不检查申请 GPU 数是否超过集群容量，那是放行的职责。

### 字段映射

| 来源 | 类别 | 写到哪里 | 托管 | 独立 |
|---|---|---|---|---|
| 任务 ID | 任务事实 | 名称；Job 与 Pod 模板的标签 `mini-ai-platform.io/task-id` | ✓ | ✓ |
| 执行轮次 | 任务事实，本期恒为 1 | 名称；Job 与 Pod 模板的标签 `mini-ai-platform.io/round`（十进制字符串） | ✓ | ✓ |
| 申请 GPU 数 | 任务事实 | 容器 `requests` 与 `limits` 中的 `nvidia.com/gpu`，两处相等 | ✓ | ✓ |
| 任务名 | 任务事实，只作展示 | Job 注解 `mini-ai-platform.io/task-name`，Pod 模板不带 | ✓ | ✓ |
| 托管者 | 参数 | Job 与 Pod 模板的标签 `mini-ai-platform.io/managed-by` | ✓ | ✗ |
| 删除保护 | 固定 | Job 的 finalizer `mini-ai-platform.io/result-sync` | ✓ | ✗ |
| 运行秒数 N | 参数 | 容器命令为 exec 形式的 `sleep N`；`activeDeadlineSeconds = N + 60` | ✓ | ✓ |
| 命名空间、镜像、拉取策略 | 参数 | `metadata.namespace`、容器 `image`、`imagePullPolicy` | ✓ | ✓ |
| 固定字段 | 固定 | `backoffLimit: 0`；`restartPolicy: Never`；`ttlSecondsAfterFinished: 300`；`terminationGracePeriodSeconds: 5`；nodeSelector `mini-ai-platform.io/gpu-node: "true"`；单个容器，名为 `task` | ✓ | ✓ |
| 提交序号、提交时间、状态、排队原因、放置节点 | 不映射 | 节点由 kube-scheduler 选择，其余是平台内部事实 | — | — |

- **名称**为 `mini-ai-t<任务ID>-r<执行轮次>`，第 1 轮共 48 个字符，与门禁实测的格式相同。名称由任务 ID 和执行轮次唯一确定，创建超时后可以按同名认领。不用 `generateName`。
- **身份**由名称和托管者、任务 ID、执行轮次三个标签共同确定，不比较 Job spec。已带删除时间戳的对象即使身份吻合，也按 Terminating 处理，不正常认领。平台的托管者值 `mini-ai-platform` 与门禁的 `mini-ai-gate` 不同，双方不会认领对方的对象。
- **任务名**只写进 Job 注解，方便在 `kubectl describe job` 中辨认。平台从不回读它，用户输入的名称不影响身份判定。`no`、`1.0` 这类名称在 YAML 中带引号输出，按 Kubernetes 的解码路径仍是字符串。
- **执行轮次**本期恒为 1，平台不主动重试。保留它是为了以后加入重试时不必改名称格式，旧轮次的迟到事件也能被识别。
- **不设** `nodeName`、toleration 和 affinity。具体节点交给 kube-scheduler（第 2 问）。
- **不重试。** `backoffLimit: 0` 加 `restartPolicy: Never`，Pod 失败后 Job 直接失败。Kubernetes 不保证容器只启动一次，平台靠终态不可逆和额度最多归还一次保证一致，不依赖“只运行一次”。

### 运行秒数与截止时间

- **运行秒数是参数，不是任务事实。** Kubernetes 模式下由 `--run-seconds` 提供，默认 60。同一次运行中所有任务的时长相同。模拟模式的提交契约不变，仍不接收运行时长（REQ-013）。
- **`sleep N` 只是工作负载的替身。** Kubernetes 模式拒绝手动完成，Job 必须自己结束，演示时用 `sleep N` 代替真实程序。Job 本身没有“运行时长”这个字段。真实部署时，用户提供的命令决定何时结束，平台既不要求、也不预知运行时长。以后若要按任务指定时长，可以追加一个可选的提交字段覆盖默认值。
- **截止时间为 N + 60 秒**，相对 Job 的 `status.startTime` 计时，包括 Pod Pending 的时间。一直 Pending 的 Job 到期后会带上原因为 `DeadlineExceeded` 的失败条件。平台确认失败终态后归还额度，见[平台实测](evidence/k8s-dispatch.md#等待超时和失败回写)。
- **截止时间与运行秒数绑定只适用于演示。** 它把“模拟时长”和“最长运行时间上限”绑在一起。真实部署应改为独立的最长运行时间策略（平台默认值或用户指定），不能从运行时长推出。本期不实现这一策略。

### 两种形态

托管 Job 由平台派发，独立示例供评审人和实验直接使用。两者只差两处，其余字段相同，由金标准测试核对。

| 项目 | 托管 Job | 独立示例 |
|---|---|---|
| Job 与 Pod 模板的托管者标签 | `mini-ai-platform.io/managed-by: mini-ai-platform` | 无 |
| finalizer | `mini-ai-platform.io/result-sync` | 无 |
| 由谁使用 | 平台派发（08K）、实验 2 | 本文示例与实验 1、3 |
| 平台是否监听、认领 | 按托管者标签监听，身份吻合时认领 | 不在平台的监听范围内，不认领、不清理 |
| 结束后的清理 | 平台持久化结果后移除 finalizer，Job 结束 300 秒后由 TTL 发起删除。若 TTL 先到期，Job 带上删除时间戳。级联删除可先清除 Pod，仍受保护的 Job 保留到平台移除 finalizer | 结束 300 秒后由 TTL 删除，不依赖平台进程 |

**终止宽限。** 删除正在运行的 S1 时，Job 默认采用后台级联删除。Pod 首次带上删除标记时，`deletionGracePeriodSeconds` 为 5，`deletionTimestamp` 已是宽限截止时刻。容器退出时间应与该字段比较。删除请求、级联处理和对象消失各有耗时，不能用这 5 秒承诺平台取消的总耗时。

独立示例不带删除保护，是为了让评审人复制到自己的集群后能自行删除。带 `result-sync` 的 Job 在没有平台进程的集群里会一直卡在 Terminating。

### 独立示例

下面的 YAML 就是金标准 `internal/jobmanifest/testdata/S1.yaml`：任务 ID `9d58a71a-76d6-49c9-8144-74a9054e33b6`，执行轮次 1，申请 4 个 GPU，任务名 `resnet-demo`，映射参数取平台默认值。`make check` 逐字节核对本节代码块与金标准，只忽略末尾换行。

<!-- jobmanifest-example: S1 -->
```yaml
apiVersion: batch/v1
kind: Job
metadata:
  annotations:
    mini-ai-platform.io/task-name: resnet-demo
  labels:
    mini-ai-platform.io/round: "1"
    mini-ai-platform.io/task-id: 9d58a71a-76d6-49c9-8144-74a9054e33b6
  name: mini-ai-t9d58a71a-76d6-49c9-8144-74a9054e33b6-r1
  namespace: mini-ai-platform
spec:
  activeDeadlineSeconds: 120
  backoffLimit: 0
  template:
    metadata:
      labels:
        mini-ai-platform.io/round: "1"
        mini-ai-platform.io/task-id: 9d58a71a-76d6-49c9-8144-74a9054e33b6
    spec:
      containers:
      - command:
        - sleep
        - "60"
        image: busybox@sha256:850f8d5ddea5167d5818f023fbbf809d9dcffc9d3c844e597e26b27b401ab7d5
        imagePullPolicy: Never
        name: task
        resources:
          limits:
            nvidia.com/gpu: "4"
          requests:
            nvidia.com/gpu: "4"
      nodeSelector:
        mini-ai-platform.io/gpu-node: "true"
      restartPolicy: Never
      terminationGracePeriodSeconds: 5
  ttlSecondsAfterFinished: 300
```

**在门禁的 kind 集群上执行。** 门禁的实验集群用完即删，没有集群时先按门禁证据的[从零复跑](evidence/k8s-gate.md#从零复跑)建一轮并保留。门禁建群时已在三个节点预装这个 BusyBox digest，但只创建 `mini-ai-gate` 命名空间，所以要先建 `mini-ai-platform`。在仓库根目录执行：

```bash
export KUBECONFIG="$PWD/.local/k8s-gate.kubeconfig"
kubectl create namespace mini-ai-platform
kubectl create -f internal/jobmanifest/testdata/S1.yaml
```

**在其他集群上执行**，需满足以下前提：

1. 先建命名空间：`kubectl create namespace mini-ai-platform`。
2. 把拉取策略改为 `IfNotPresent`。默认的 `Never` 只适用于预装了镜像的 kind，其他集群上 Pod 会停在 `ErrImageNeverPull`。改用 `IfNotPresent` 后，节点要能按 digest 从 Docker Hub 拉取 BusyBox。
3. 用于运行的节点带平台 GPU 节点标签：`kubectl label node <节点名> mini-ai-platform.io/gpu-node=true`。
4. 至少一个带该标签的节点可分配 4 个 `nvidia.com/gpu`，因为 S1 申请 4 个，而且必须由同一个节点满足。执行时该节点的空闲量（可分配量减去已分配量）也要不少于 4 个，否则 Pod 会 Pending（第 3 问）。可用 `kubectl get nodes -l mini-ai-platform.io/gpu-node=true -o custom-columns='NAME:.metadata.name,GPU:.status.allocatable.nvidia\.com/gpu'` 查看。

```bash
kubectl create namespace mini-ai-platform
sed 's/imagePullPolicy: Never/imagePullPolicy: IfNotPresent/' internal/jobmanifest/testdata/S1.yaml | kubectl create -f -
```

映射不加 toleration。节点带效果为 `NoSchedule` 或 `NoExecute` 的污点时，这个 Pod 不会被调度到该节点；`PreferNoSchedule` 只是软偏好，不阻止调度。集群启用 ExtendedResourceToleration 准入插件时，会为申请 `nvidia.com/gpu` 的 Pod 自动补上对同名 `NoSchedule` 污点的容忍，其他污点仍然生效。

Job 结束 300 秒后由 TTL 自行删除，不需要手动清理。名称固定，三份金标准也同名：创建时若返回 `AlreadyExists`，说明集群中已有同名 Job，它可能是带删除保护的托管样例或别人的对象，不要按名称删除它。

**证据**：金标准测试（S1–S3 与金标准逐字节相同；独立解析核对名称、三个标签、注解、申请 GPU 数和清理字段；托管形态去掉两处差异后与独立形态相同；本节代码块与 S1 一致）；门禁原型实测（054、058：`mini-ai-t<任务ID>-r<执行轮次>` 的名称和三个归属标签可创建并按同名认领）。06 kind 实测（011、013、017）确认 S1 能运行，截止时间计入 Pending，删除时 5 秒终止宽限生效。06 kind 实测（019、022、024）确认 S2 完成 300 秒后出现删除时间戳，关联 Pod 消失且只剩 `result-sync` 后，Job 又保留了至少 30 秒。

## 2. 如何声明 GPU，集群如何分配节点和设备

**声明。** GPU 是扩展资源 `nvidia.com/gpu`，只能是整数，不能超卖。容器的 `requests` 和 `limits` 都写申请 GPU 数，两者相等。Kubernetes 要求扩展资源的请求与上限相等，只写 `limits` 时会用它补齐 `requests`。两处都写明，清单就不依赖这条默认规则。放置约束只有 nodeSelector `mini-ai-platform.io/gpu-node: "true"`，把 Pod 限定在平台的 GPU 节点上，不指定具体节点。

**kube-scheduler 选择节点。** Pod 创建后没有 `nodeName`，由 kube-scheduler 处理：

1. **过滤**：排除不满足调度约束的节点，包括标签不匹配 nodeSelector 的节点、带有 Pod 不能容忍的 `NoSchedule` 或 `NoExecute` 污点的节点，以及资源不足的节点。`PreferNoSchedule` 污点只在打分时降低节点的优先级。资源是否足够按单个节点计算：节点的 `allocatable` 减去已绑定且未进入终态的 Pod 的请求之和，须不少于本 Pod 的请求。
2. **打分**：在剩下的节点中按打分插件选一个。
3. **绑定**：把选中的节点写入 Pod 的 `spec.nodeName`。没有可用节点时，Pod 保持 Pending，带 `PodScheduled=False` 条件和 FailedScheduling 事件，等集群变化后重试。

门禁实测中，GPU 请求确实参与了过滤：满载和碎片场景都因单节点 GPU 不足而 Pending，释放 4 个 GPU 后原先等待的 Pod 被调度。集群不保证 Best Fit。默认打分是否只看 CPU 和内存、是否倾向于分散放置，还没有核实。

**kubelet 与 device plugin 分配设备。** 选节点只决定 Pod 去哪个节点，具体用哪几块 GPU 由该节点决定：

- device plugin 是节点上的进程，向 kubelet 注册资源名，上报设备列表及其健康状态，节点的 `capacity` 和 `allocatable` 由此得来。
- Pod 绑定后，kubelet 的设备管理器从空闲设备中选出与请求数相同的设备，调用 device plugin 的 Allocate，把返回的设备节点、环境变量和挂载注入容器。这些设备在 Pod 结束前不会分给别的 Pod。
- 真实 GPU 还需要节点驱动和容器运行时的支持，这些由 device plugin 的部署方案负责，平台不涉及。

**模拟 GPU 不覆盖设备分配这一层。** 门禁直接通过 Node 的 `status` 子资源写入 `capacity`，没有 device plugin，容器得不到任何设备。门禁中的 Pod 能按数量调度并运行，只说明调度层按数量工作，不说明真实设备能被正确分配。本项目没有真实 GPU 的证据。

**证据**：门禁原型实测（011、012、101：模拟 GPU 登记后 `capacity` 与 `allocatable` 同步为 4/4 和 2/2；034、035：GPU 请求参与节点过滤，满载与碎片场景因单节点不足而 Pending，释放后重新调度，不保证 Best Fit）；未验证（设备分配：本项目不使用 device plugin 和真实 GPU，没有安排后续阶段；默认打分是否考虑 GPU：08K 维持现状后不再安排实验）。

## 3. Pod 长时间 Pending 时如何定位原因

先找到 Pod，看它是否已经绑定节点。Pending 分两种，排查方向完全不同。下面的命令以 S1 为例，排查其他任务时替换任务 ID。

```bash
ns=mini-ai-platform
sel=mini-ai-platform.io/task-id=9d58a71a-76d6-49c9-8144-74a9054e33b6,mini-ai-platform.io/round=1
kubectl get pods -n "$ns" -l "$sel" -o wide    # NODE 为 <none> 表示尚未调度
pod=$(kubectl get pods -n "$ns" -l "$sel" -o jsonpath='{.items[0].metadata.name}')
kubectl get pod "$pod" -n "$ns" -o jsonpath='{.spec.nodeName}{"\n"}{range .status.conditions[*]}{.type}={.status} {.reason} {.message}{"\n"}{end}'
kubectl describe pod "$pod" -n "$ns"           # 末尾的 Events
```

### 尚未调度

**表现**：`spec.nodeName` 为空，条件 `PodScheduled=False`，原因 `Unschedulable`。`kubectl describe pod` 的 Events 中有 default-scheduler 的 FailedScheduling 事件，消息按原因统计各节点。门禁满载时的消息为：

```text
0/3 nodes are available: 1 node(s) had untolerated taint(s), 2 Insufficient nvidia.com/gpu.
```

**常见原因与核对方法**：

| 消息中的原因 | 含义 | 核对 |
|---|---|---|
| `Insufficient nvidia.com/gpu` | 没有一个节点的空闲 GPU 够用 | 比较各节点的可分配量与已分配量。总空闲量足够而单节点都不够时，就是集群一侧的资源碎片 |
| `didn't match Pod's node affinity/selector` | 节点缺少平台 GPU 节点标签 | 查看节点标签 |
| `had untolerated taint(s)` | 节点有 Pod 不能容忍的 `NoSchedule` 或 `NoExecute` 污点 | 查看节点污点的键和效果。门禁中只有控制面带污点，属于正常排除 |

```bash
kubectl get nodes -L mini-ai-platform.io/gpu-node
kubectl get nodes -o custom-columns='NAME:.metadata.name,GPU:.status.allocatable.nvidia\.com/gpu,TAINT_KEYS:.spec.taints[*].key,TAINT_EFFECTS:.spec.taints[*].effect'
kubectl describe node <节点名>    # Allocated resources 一节中 nvidia.com/gpu 的 Requests
```

已分配量统计的是绑定到该节点、尚未进入终态的所有 Pod，包括其他命名空间的 Pod。Pod 进入终态时集群就释放它的 GPU，不等 Pod 对象删除，所以已结束但未删除的 Pod 不会造成 Pending。反过来，正在终止但仍为 Running 的 Pod 在宽限期结束前一直占着 GPU：门禁中旧 Pod 的宽限期为 60 秒，新 Pod 在这段时间内因 GPU 不足 Pending，旧 Pod 进入 Failed 后才被调度。平台在 Kubernetes 模式下只按总量放行，不掌握各节点的空闲量，任务可能已被放行而 Pod 因单节点空闲不足 Pending（第 5 问）。

### 已绑定节点但仍 Pending

**表现**：`spec.nodeName` 已有值，`PodScheduled=True`，但容器还没启动。拉取镜像、创建容器期间短暂处于这种状态是正常的，门禁运行 037 中，Pod 绑定后不到一秒就进入 Running。长时间停留时，看容器的等待原因：

```bash
kubectl get pod "$pod" -n "$ns" -o jsonpath='{range .status.containerStatuses[*]}{.name}: {.state.waiting.reason} {.state.waiting.message}{"\n"}{end}'
```

| 等待原因 | 含义 | 处理 |
|---|---|---|
| `ErrImageNeverPull` | 拉取策略为 `Never`，节点上没有这个镜像 | 在节点预装镜像，或按第 1 问改用 `IfNotPresent` |
| `ErrImagePull`、`ImagePullBackOff` | 节点拉取镜像失败，例如无法访问镜像仓库 | 看 Events 中的拉取错误，检查网络和镜像引用 |
| `ContainerCreating` 长时间不变 | 容器创建受阻，例如存储卷或运行时问题 | 看 Events，必要时查看节点上的 kubelet 日志 |

### 截止时间到期后

截止时间相对 Job 的 `status.startTime` 计时。这段时间包括 Pod Pending 的时间。06 kind 实测（011、013、017）中，S1 的 Pod 始终没有绑定节点。Job 在第 120 秒出现 `FailureTarget=True`，Pod 删除后在第 121 秒出现 `Failed=True`，两者的原因都是 `DeadlineExceeded`。平台在观测到 `Failed=True` 时把任务记为失败，保留原因并归还额度。

```bash
kubectl get job -n "$ns" -l "$sel" -o jsonpath='{range .items[*]}{.metadata.name} startTime={.status.startTime}{"\n"}{range .status.conditions[*]}{.type}={.status} {.reason} {.lastTransitionTime}{"\n"}{end}{end}'
```

**证据**：门禁原型实测（034、035：尚未调度时的 `PodScheduled=False`、`Unschedulable`、FailedScheduling 事件消息和节点的 GPU 已分配量；037、042：Pod 绑定节点后短暂仍为 Pending，不到一秒进入 Running；065–068：Pod 进入终态即释放 GPU，早于对象删除，终止中仍为 Running 的 Pod 在宽限期内占着 GPU）。06 kind 实测（011、013、017）确认一直 Pending 的 Job 到期失败。未验证（节点选择器不匹配和各种镜像等待原因，门禁未复现，本阶段不安排实验）。

## 4. 平台如何获取任务在 Kubernetes 中的实际运行状态

平台按额度放行并派发 Job，通过监听回写执行进展和终态。已放行任务取消时先持久化取消意图，按 UID 前台级联删除 Job，再移除删除保护。平台绕过缓存直接列举，确认相关 Job 和 Pod 都已消失、本进程的创建请求都已返回后才结束取消。

**监听。** 平台用 informer 在平台命名空间内按标签 `mini-ai-platform.io/managed-by=mini-ai-platform` 监听 Job 和 Pod，按 `mini-ai-platform.io/gpu-node=true` 监听 Node 的可分配量。监听只接收变化通知，不轮询对象状态。Job 和 Pod 的通知只将任务 ID 入队，Node 的通知只将容量重算项入队。单个 worker 读取缓存，按名称和三个归属标签核对 Job，再由服务在写锁和事务内重读任务，核对执行轮次、已记录的 Job UID 和 Pod 的 Job 控制器 UID。放行提交后、启动同步完成后以及每 60 秒扫描数据库时也会入队。监听因 410 Expired 断流时，重新列举后再继续监听。

**门禁只读对账。** 门禁重启后按托管者标签重新列举 Job，与本地记录的执行轮次逐项比较，分为一致、状态不一致、集群缺失和集群多出。**空列表一律记为 Unknown**，列举失败也记为 Unknown：一次空列表不足以证明 Job 已不存在，不能据此归还额度。代价是平台 Job 被外部全部删除时，对账也不会报告集群缺失。

**状态判断依据。** 平台分别展示平台放行、Job 创建和 Pod 实际运行三种状态（架构 §6），不把“任务已放行”当作“程序在运行”。

| 状态 | 判断依据 |
|---|---|
| Job 已创建，Pod 尚未运行 | Job 存在，关联 Pod 的阶段仍为 Pending（Job 的 `active` 计数此时可能已是 1） |
| 工作负载实际运行 | 关联 Pod 的阶段为 Running，容器状态为 running |
| 最终结果 | Job 的 `Complete=True` 或 `Failed=True` 及其原因 |

- Job 的 `active` 计数在 Pod 尚未运行时就可能变为 1，不能用它判断程序已经运行。
- 只有 `SuccessCriteriaMet` 或 `FailureTarget` 条件时，Pod 可能还在终止，不提前确认终态。
- 未进入终态、已带删除时间戳的 Job 按 Terminating 处理。

**资源释放与结果回写。** Pod 进入终态时集群立即释放 GPU，早于 Pod 对象删除，平台不能把“Pod 对象仍存在”当作“GPU 仍被占用”。平台在同一事务内写入终态和一条结束事件，归还额度并重新调度。提交后才移除删除保护 `result-sync`。移除失败时由工作队列重试，已归还的额度不会再归还。属于已记录 Job UID 的迟到 Pod 仍可补充执行信息和容器启动事件，任务结局保持不变。若 TTL 到期时仍有删除保护，Pod 可以先消失，Job 仍保留终态条件。平台可从带删除时间戳的 Job 读取结果。

**证据**：门禁原型实测（037、042、045：informer 按托管者标签收到 Job 和 Pod 的创建、Pending、Running、Succeeded 和删除通知，Job 在 Pod 运行前已是 `active=1`，结束时 `Complete=True`，按平台 GPU 节点标签收到 Node 可分配量的变化；063、064：重启后重新列举并完成只读对账，空列表和列举失败均为 Unknown；065–068：Pod 进入终态即释放 GPU）。[08K 平台实测](evidence/k8s-dispatch.md)核对了托管任务监听、成功与失败回写、归还额度和取消清理。[09K 重启实测](evidence/k8s-reconcile.md)观察到停机期间完成的 Job 在 TTL 到期后仍受保护，平台重启后回写完成，排队任务随即放行一次。[数据库状态注入](evidence/k8s-reconcile.md#s1-数据库状态注入)模拟创建后尚未记录 UID，平台重启后在同名 Job 结束前认领原 UID，全程只观察到一次同名 ADDED。[外部删除实测](evidence/k8s-reconcile.md#008-外部删除)中，Job 正在删除但没有终态条件，平台保留 RUNNING 和额度，用户取消后直接列举确认清空，只归还一次，未重新派发。真实的创建与回写间中断和其他崩溃点尚无集群证据。410 Expired 断流后的重新列举、继续监听只有客户端测试。06 kind 实测（011、013、017）观察到 `DeadlineExceeded` 的两个失败条件。06 kind 实测（019、022、024）确认 TTL 到期、关联 Pod 消失后，S2 仍保留 `Complete=True`。脚本只移除 `result-sync`，从发起 patch 到观察到 Job 消失分别用时 115、437 和 126 毫秒。

## 5. 平台的模拟调度逻辑与 kube-scheduler 各自负责什么

两种执行模式共用同一套队列规则，容量模型不同。模拟模式下平台自己就是调度器，Kubernetes 模式下平台只决定“放不放”，“放到哪里”交给集群。

| 职责 | 模拟模式（平台） | Kubernetes 模式（平台） | Kubernetes 模式（集群） |
|---|---|---|---|
| 拒绝超限申请 | 申请 GPU 数超过最大单节点容量时拒绝（REQ-013） | 同左，按合格节点的可分配量计；没有合格节点时不校验，任务排队 | — |
| 排队顺序 | 按提交序号，队列规则可选可运行优先或严格先来 | 同模拟模式 | — |
| 放行判断 | 有单个节点能容纳整个请求 | 申请 GPU 数不超过最大单节点容量，且已放行额度加申请 GPU 数不超过合格节点的可分配总量 | — |
| 选择节点 | Best Fit（默认）或 First Fit | 不参与 | kube-scheduler 按资源请求和调度约束选择 |
| 分配设备 | 按槽位编号记账，没有实际设备 | 不参与 | kubelet 设备管理器经 device plugin 分配 |
| 排队原因 | 总量不足、资源碎片、被队头阻塞 | 总量不足、被队头阻塞 | 不适用。Pod 未被调度的原因见 FailedScheduling 事件 |
| 结束与归还 | 用户完成或取消，释放槽位 | Job 结束、截止时间失败或用户取消，核实后归还额度 | Pod 进入终态即释放 GPU |

模拟模式的职责已经实现，细节见[架构 §3](architecture.md#3-模拟模式的一致性)，本文只把它作为对照。

**分工的代价。** Kubernetes 模式下，平台按合格节点的可分配总量放行，不跟踪各节点空闲量，也不维护第二份槽位账本。因此可能出现额度够、但没有单个节点空闲足够的情况：任务在平台中已放行并占用额度，Pod 却因单节点空闲不足 Pending，还可能挡住集群里本来放得下的小任务。这是集群一侧的资源碎片，平台看不到各节点空闲量，不会把它报告为排队原因。门禁的碎片场景演示了这种情况：空闲总量为 5（节点 A 空闲 3，B 空闲 2），申请 4 个 GPU 的 Pod 保持 Pending。

**截止时间。** 平台不观察各节点空闲量。一直 Pending 的 Job 在截止时间到期后失败，平台据此进入失败终态并归还额度，任务不会永远占着额度。代价是截止时间同时覆盖 Pending 和运行：默认运行 60 秒，Pod 若 Pending 70 秒后才开始运行，只能运行约 50 秒就被中断，任务以失败结束。08K 选定维持现状，不改为放行前参考集群观测，也不由平台指定节点（后者与架构 §6“具体节点由集群选择”冲突）。截止时间失败记为失败终态，原因 `DeadlineExceeded` 原样记录，不细分失败原因。

**证据**：[08K 平台实测](evidence/k8s-dispatch.md)核对了 4+2 GPU 放行和总量不足排队，以及 Pending 超时失败后归还额度并放行下一项。严格先来下的被队头阻塞见[服务测试](../internal/service/kubernetes_test.go)，未做 kind 实测。门禁原型实测（034、035：空闲总量 5、单节点最多空闲 3 时，申请 4 个 GPU 的 Pod 保持 Pending；kube-scheduler 按单节点 GPU 请求选择节点）。06 kind 实测（011、013、017）确认独立 Job 的截止时间计入 Pending。

## 6. 已知限制

1. **模拟 GPU 没有设备分配。** 门禁只证明集群按 GPU 数量调度。真实设备的分配、隔离和健康检查都由 device plugin 负责，本项目没有证据。
2. **集群一侧的资源碎片会导致已放行任务的 Pod Pending。** 平台不跟踪各节点空闲量，只靠截止时间以失败兜底，Pending 期间额度一直被占用。08K 选定维持现状，不另行复现这种阻塞。
3. **截止时间计入 Pending。** 06 kind 实测（011、013、017）确认一直 Pending 的 Job 到期失败。由此可推知，Pending 时间过长的任务即使随后启动，也可能运行不满设定的秒数就被中断。实验没有复现先等待再运行的情形。
4. **重启时改了运行秒数，平台会认领 spec 不同的旧 Job。** 身份只看名称和三个归属标签，不比较 spec，旧 Job 仍按原来的命令和截止时间运行。[重启实测](evidence/k8s-reconcile.md)三段均保持运行秒数不变，未验证修改参数后的认领。
5. **默认拉取策略 `Never` 只适用于预装镜像的 kind。** 其他集群须改为 `IfNotPresent` 并能访问镜像仓库。
6. **执行轮次本期恒为 1。** 已记录 UID 的任务在 Job 被外部删除或失败后都不重新派发。Job 正在删除时，平台仍可根据同一 UID 的终态条件为 RUNNING 任务回写结果，见[客户端重启测试](evidence/k8s-reconcile.md#客户端重启测试)。若 Job 已消失或正在删除且未观测到终态条件，任务保持 RUNNING 并占住额度，由用户取消恢复，见[外部删除实测](evidence/k8s-reconcile.md#008-外部删除)。
7. **`sleep N` 只是工作负载的替身。** 截止时间与运行秒数绑定只适用于演示，真实部署需要独立的最长运行时间策略（平台默认值或用户指定），本期不实现。同一次运行中所有任务的时长相同。
8. **只支持批处理 Job，不支持推理服务等常驻负载。** 任务模型依赖终态：额度在任务进入终态时归还，队列靠归还推进。常驻服务不会自然结束，还涉及副本数、扩缩容和按副本占用额度，与“每项任务最多归还一次”不兼容。
9. **不加 toleration 和 affinity。** GPU 节点带 `NoSchedule` 或 `NoExecute` 污点时，平台的 Pod 不会被调度到这些节点。ExtendedResourceToleration 准入插件只自动容忍与申请资源同名的 `NoSchedule` 污点，其他污点仍需另行处理。平台也无法表达机型、拓扑等放置偏好。
10. **5 秒终止宽限只约束 Pod 终止阶段。** 06 kind 实测（011、013、017）中，删除运行中的独立 S1 后，BusyBox 的 `sleep` 以 137 退出，`finishedAt` 与首次记录的宽限截止时刻一致。[平台取消实测](evidence/k8s-dispatch.md#取消)分别记录了对象消失和平台确认取消的耗时。06 kind 实测（019、022、024）中，TTL 到期后 `result-sync` 能保留托管 Job，关联 Pod 已被清除。[平台成功回写](evidence/k8s-dispatch.md#派发和成功回写)另用数据库故障注入核对提交与移除保护的先后。

### 扩展方向

- **常驻负载**：新增工作负载类型（例如 Deployment），定义服务的生命周期（启动、就绪、扩缩容、下线），并把额度改为按副本计，归还时机也随之改变。可参考 Kueue 的工作负载准入和配额模型。
- **最长运行时间策略**：与运行时长解耦，由平台默认值或用户指定，用来设置截止时间。
- **按任务指定运行时长**：作为可选的提交字段追加，覆盖启动参数的默认值。
- **真实 GPU**：部署 device plugin，按集群的污点约定补充 toleration，用真实 GPU 镜像替换 BusyBox 后，重新验证第 2 问的设备分配。
- **重试**：定义执行轮次的递增规则，失败后以新轮次重新派发，旧轮次的迟到事件由轮次标签识别。
