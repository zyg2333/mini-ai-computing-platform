# 01: Job 映射、金标准与离线核对

**What to build:** 平台开发者和评审人能把一项**任务**的事实（任务 ID、**执行轮次**、申请 GPU 数、任务名）和一组映射参数交给映射，得到托管或独立形态的 Job 对象及其 YAML，输入不合法时得到错误。同样的输入总是生成逐字节相同的 YAML。三份人工审核的金标准和一组不调用映射代码的独立断言证明任务标识和 GPU 申请量正确，并证明两种形态只差两处。门禁命名与映射的一致性也由测试守住。全部测试在默认检查中运行，不需要集群。

**Blocked by:** None (can start immediately)

**Status:** resolved

规格：`.scratch/k8s-design/spec.md`（映射的接口、字段映射、确定性；金标准样例；验收例 1–4、6、7、9；用户故事 1–12、14–17、19–24、26、27）

- [x] 新建 `jobmanifest` 模块，只依赖 Kubernetes 的 API 类型和 apimachinery，不依赖 client-go、存储、服务或 HTTP。其余生产代码不改
- [x] 公开入口：
  - 输入任务事实、映射参数和形态，输出 Job 对象；另提供序列化为 YAML 的函数。
  - 身份构造（名称和三个归属标签）单独公开。
  - 平台默认参数：托管者 `mini-ai-platform`，命名空间 `mini-ai-platform`，运行秒数 60，门禁预装的 BusyBox digest，拉取策略 `Never`。
- [x] 字段按规格的字段映射表生成。托管形态比独立形态只多两处：Job 与 Pod 模板上的托管者标签，以及 `mini-ai-platform.io/result-sync` finalizer
- [x] 输入校验按规格逐条实现，任一不满足就返回错误、不输出清单。其中任务 ID 必须是小写的规范 UUID v4，且为 RFC 4122 变体
- [x] 序列化不含时间戳和随机后缀，映射键顺序固定，并去掉不承载信息的零值字段
- [x] 三份金标准 S1–S3 按规格的样例表生成，逐字段对照字段映射表审阅后入库。之后只能显式重新生成，变化经 PR diff 审核
- [x] 测试（映射的公开入口和金标准文件）：
  - 验收例 1：用 S2 做独立解析。断言按字段映射表手写，不调用映射代码，不复用其常量
  - 验收例 2：S1–S3 各生成两次，其中一次在独立子进程中，与金标准三者相同
  - 验收例 3：形态差异
  - 验收例 4：S3 走 Kubernetes 的 YAML 转 JSON 路径，注解值是字符串 `no`；含去掉引号必须失败的反向对照
  - 验收例 7：每类非法输入各一行
  - 验收例 9：非默认参数，使用与金标准不同的任务 ID，对 Job 对象和 YAML 分别断言
- [x] 验收例 6：在门禁程序内只新增一个测试文件，断言门禁与映射对同一任务 ID 和轮次生成相同的名称、任务 ID 标签和轮次标签，三个标签的键相同、只有托管者的值不同。门禁程序代码不改
- [x] `make check` 通过

## Comments

- 已按规格字段表逐项核对 `internal/jobmanifest/testdata/` 中的 S1–S3。三份的 GPU requests 和 limits 分别同为 4、2、1。S1 无托管者标签和删除保护，S2 保留“训练 甲”，S3 的 `"no"` 去掉引号后按 Kubernetes 解码路径变为布尔值。以上为实现和内部审查核对，金标准仍请人工评审 diff。
- `make check` 和 `go test -race -count=1 ./internal/jobmanifest ./cmd/k8s-gate` 均通过。只在有意变更金标准时运行 `go test ./internal/jobmanifest -run '^TestGoldenJobs$' -update`，逐字段审阅 PR diff。
- 留给 02、03：文档和实验 1、3 共用 `internal/jobmanifest/testdata/S1.yaml`。文档只忽略末尾换行，实验只在提交副本上注入本轮标签。
- 留给 04：实验 2 使用 `internal/jobmanifest/testdata/S2.yaml`。它与 S1 同名，清理前核对 UID 和归属，只移除本轮对象的 `mini-ai-platform.io/result-sync`。
- 留给后续规格 07：在 `docs/verification.md` 中把 REQ-008 关联到金标准、独立解析、形态差异和 02 的文档一致性测试，统一用 `make check` 运行。
- 留给后续规格 08K：门禁只复用 `jobmanifest.NewIdentity`，注入 `mini-ai-gate`，继续自行构造不带 `result-sync` 的实验 Job。迁移后删除 `cmd/k8s-gate/jobmanifest_test.go` 并复核门禁条件 3–5。平台派发用 `jobmanifest.NewJob` 的 `Managed` 形态，接入默认 60 秒的运行参数。
