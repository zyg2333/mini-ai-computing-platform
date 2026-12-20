## 变更范围

- 在 README 集中展示交付状态、架构、技术选型和两条启动路径。将操作走查和配置移入使用指南，补充控制台截图、AI 使用说明、Kubernetes 五问摘要与分工图，以及按需求查找测试的验证对照表。
- 新增多阶段 Docker 构建。非 root 容器在同一端口提供页面和 API，将 SQLite 数据保存在命名卷中。CI 在浏览器测试后构建镜像并验证容器正常退出、重建后任务仍在。
- 新增 `make demo` 和 `--url` 演示入口，覆盖六个必测场景和独立碎片示例。重复完成、重复取消及非法请求前后还会比较任务详情和事件历史。演示由人工运行。模拟调度、存储、HTTP 契约和控制台行为保持不变。

## 关联的需求或票据

- REQ-009、REQ-010、REQ-011、REQ-017 及需求 §7 的交付核对表。关联 REQ-007、REQ-008、REQ-015、REQ-018、REQ-019 和 AC-01 至 AC-06。
- `.scratch/baseline-release/spec.md` 与 `.scratch/baseline-release/issues/` 下的 01–07。08 的合入前核对记录见 `08-acceptance-merge-and-baseline-tag.md` 的 Comments。

## 实际执行的验证

**本地已验证**

在 WSL2 的临时克隆中验证实现提交 `2e4182f`，并复测演示脚本修复 `5e5a51f`。使用 Go 1.27.5、Node.js 24.14.1、Docker Engine 29.10.2 和已安装的 Chromium。

- [x] `make deps` 使用本机 npm 缓存完成安装。`make run` 启动后顶栏显示 `2e4182f`，首页、健康检查、三个查询接口和 `make dev-web` 的 Vite 首页均返回 200。
- [x] `GOFLAGS=-count=1 make check` 通过，含静态检查、类型检查、Go 竞态测试、89 项前端测试、24 项脚本测试、E2E 启动脚本中断检查和生成类型无差异检查。另跑 `go test -race -count=1 ./internal/httpapi ./internal/jobmanifest` 通过。
- [x] `make smoke` 和 `make e2e` 通过。Chromium 覆盖 AC-01 至 AC-04 和申请 0 个 GPU 的字段错误。`make bench-sched` 输出与留存报告逐字节一致。
- [x] `make image` 和带无效 HTTP 代理的 `make smoke-image` 通过。首页与本地构建产物一致，版本正确，停止后退出码为 0，同卷重建后按原 ID 查回任务，容器和卷已清理。
- [x] 带无效 HTTP 代理运行 `make demo`，16 步均符合预期。临时模拟重复完成改写结束时间、非法提交多出事件，两次均报告差异并退出 1。
- [x] `node scripts/demo.mjs --url "$url"` 结束后，Chromium 自动刷新显示全局空闲 4、B 运行、C 已取消。首次定位器等待超时，改用逐帧观察后均在 5 秒内看到预期状态，修复脚本后实测 4.874 秒。另用空库加 `--scenario fragmented` 复现资源碎片。非空库、非默认拓扑或策略均拒绝执行，任务和资源未变。
- [x] 核对 README 完成度表、使用指南、Kubernetes 摘要和 AI 使用说明。仓库链接与锚点可定位，GitHub 和本机链接可打开，未发现内部阶段代号。验证对照表的 41 行共 61 处测试位置引用在当前分支均可定位。

**未验证**

- [ ] PR CI 尚未运行。需确认整个作业通过，记录总耗时和两个镜像步骤的耗时，核对 CI 中两份首页能否逐字节比对。
- [ ] 合入后核对 `main` 合入提交的 push CI。经开发者确认并创建注释标签后，再从干净克隆验证 `v0.1.0` 的版本、Docker 快速开始、验证对照表及其 CI 链接。

## 已知局限

- Kubernetes 执行模式仍在开发。现有证据限于离线 Job 映射与独立 kind 实验，平台派发、回写、取消和重启对账尚未接入。真实 GPU 设备分配未验证。
- SQLite 并发读延迟待接入集群观测回调后测量。离线基准使用固定负载和种子，未覆盖取消。
- 本次未复跑 kind 或植入缺陷实验，沿用仓库中的证据。macOS 和原生 Windows 未实测。终态任务的重复操作及不存在的任务通过 API 演示。
