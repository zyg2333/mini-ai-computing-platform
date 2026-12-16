# 01: 后端骨架与 CI

**What to build:** 开发者执行 `make dev-api` 即可启动平台进程。进程打开 SQLite，在 `/healthz` 上报告存活与就绪状态，按 Ctrl+C 或收到 SIGTERM 时优雅退出，启动失败时以非零码退出并输出明确错误。从这张票开始，每次 PR 都由 CI 运行 `make check`，目前只覆盖 Go。

**Blocked by:** None (can start immediately)

**Status:** resolved

规格：`.scratch/platform-bootstrap/spec.md`（进程入口、存储、日志、代码检查与工具链、CI 各节；测试接缝 2、3、4）

- [x] 根目录初始化单个 Go 模块，模块路径为 `github.com/zyg2333/mini-ai-computing-platform`；`go` 指令固定到本机的 1.27 补丁版本
- [x] `main` 只调用 `run(ctx, args) error` 并据此决定退出码；参数只来自命令行，包括 `--addr`（默认 `:8080`）、`--db`（默认 `.local/data/platform.db`，自动创建父目录）和 `--log-level`（默认 `info`）；`-h` 列出全部参数及默认值
- [x] 存储模块的打开函数配置 WAL、`busy_timeout=5000`、每个连接开启 `foreign_keys`，`synchronous` 保持 `FULL`，写事务使用 IMMEDIATE，连接池最多一个连接；`*sql.DB` 不暴露到存储模块之外
- [x] `GET /healthz` 在数据库可以 Ping 时返回 `200 {"status":"ok"}`，否则返回 503
- [x] 启动顺序为：解析参数 → 打开数据库 → 开始监听 → 输出一行摘要日志（版本、地址、数据库路径）；任何一步失败都返回错误，包括端口被占用
- [x] 收到 SIGINT 或 SIGTERM 时停止接收新请求，最多等待 5 秒，然后关闭数据库；HTTP 服务器设置 `ReadHeaderTimeout`
- [x] 使用 `slog` 的 `TextHandler` 输出到 stderr，代码统一使用带 context 的写法
- [x] 测试（接缝 2）：参数非法、数据库路径无法打开时，`run` 返回错误，并且不开始监听
- [x] 测试（接缝 4）：打开临时文件数据库后，`journal_mode=wal`、`foreign_keys=1`、`busy_timeout=5000` 均已生效；IMMEDIATE 事务确实生效（用测试确认 DSN 参数可用）
- [x] 测试（接缝 3）：通过组装好的 HTTP 处理器请求 `/healthz`，正常时返回 200，关闭数据库后返回 503
- [x] `staticcheck` 通过 `go.mod` 的 tool 指令登记，用 `go tool` 运行
- [x] Makefile 提供 `help`（默认目标，从 `##` 注释生成）、`dev-api`、`lint`（gofmt 检查、`go vet`、`staticcheck`）、`test`（`go test -race ./...`）、`check`
- [x] CI 只有一个 workflow 和一个 job：按 `go.mod` 安装 Go 并缓存模块，然后运行 `make check`；在 PR 和推送到 `main` 时触发；按分支设置 concurrency 并取消旧任务；权限为 `contents: read`；超时 10 分钟
- [x] 架构文档 §3 补充 SQLite 使用约束（驱动、单连接、IMMEDIATE、事务内只用事务对象、多语句读取放在事务中、连接不离开存储模块）；§5 补充日志约定与优雅退出

## Comments

- `6589977` 完成后端骨架与 CI，`67d2e4b` 修正启动摘要和 HTTP 退出逻辑。
- 本地 `make check` 和 `actionlint` 通过。实测 `make dev-api` 启动后 `GET /healthz` 返回 200，端口冲突时启动失败。直接运行二进制时，SIGINT 和 SIGTERM 均使进程以 0 退出并清理 WAL 文件。
