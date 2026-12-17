# 05: 同端口托管与冒烟测试

**What to build:** 评审人执行 `make run` 一条命令，就能在同一个端口打开页面并看到"已连接"，满足 REQ-017 的单端口要求。`make smoke` 用真实的二进制和构建产物自动验证这条链路，CI 在每次 PR 时运行它。

**Blocked by:** 04: 前端骨架与前后端连通

**Status:** resolved

规格：`.scratch/platform-bootstrap/spec.md`（进程入口、HTTP 层、Makefile、CI；测试接缝 1、2、3）

- [x] 新增 `--web-dir` 参数，默认为空（只提供 API）；指定的目录中没有 `index.html` 时，`run` 返回错误并拒绝启动
- [x] 静态托管的处理函数接收一个 `fs.FS`，进程入口传入 `root.FS()`（复核前使用 `os.DirFS(webDir)`）。以后如果改用 `go:embed`，只需替换数据来源，处理函数和测试都不用改
- [x] `/api/*` 和 `/healthz` 优先于静态托管匹配；缺失的静态资源返回标准库默认的 404；不提供 SPA 回退
- [x] 启动摘要日志中包含 `web-dir`
- [x] 测试（接缝 3，用 `fstest.MapFS` 构造静态文件）：`/` 返回 `index.html`；缺失的资源返回 404；未知的 `/api/*` 仍然返回 JSON 404，而不是 HTML
- [x] 测试（接缝 2）：`--web-dir` 指向的目录缺少 `index.html` 时，`run` 返回错误
- [x] `make build` 先构建前端到 `web/dist/`，再编译 `.local/bin/platform`，并用 `-ldflags` 注入 git 版本描述
- [x] `make run` 先构建，再用 `--web-dir web/dist` 启动；`make clean` 删除 `.local/bin/` 和 `web/dist/`
- [x] 冒烟脚本（接缝 1）在临时端口启动构建出的二进制，用 curl 检查 `/healthz` 返回 200、`/api/system` 返回 JSON、`/` 返回首页 HTML，然后发送 SIGTERM，确认进程以 0 退出；任一步失败时以非零码退出，并打印进程日志；由 `make smoke` 调用
- [x] `make check` 不包含冒烟测试；CI 在 `make check` 之后运行 `make smoke`
- [x] 目录规划补充冒烟脚本和 `.nvmrc` 的归属；说明参数解析暂时放在进程入口，REQ-012 需要拓扑配置时再建立独立的配置模块

## Comments

- 实现前 HEAD 为 `9c1e8e082b5c7b95626a5adcc0c8a4603a8da81f`。`a0377fc` 实现同端口托管、构建命令与 CI 冒烟测试。内部评审修复后的代码 HEAD 为 `270c367af4694774cfc1c163bd437800f8c61f7c`。
- 评审后补测了缺失的 `/assets/index.html` 和 `/assets/`，两者均直接返回纯文本 404。文件打开失败时，500 的错误详情只写入该请求的日志。Makefile 统一向冒烟脚本传入构建路径，脚本在启动进程前创建日志文件。
- 在本地干净副本执行 `make deps`、`make check`、`make smoke` 和 `actionlint` 均通过。Go 竞态检测和 9 个前端用例通过。10 个并发冒烟进程均在 SIGTERM 后以 0 退出，临时目录清理完毕。`make clean` 清理了两个构建目录，本地数据库校验值未变。
- 实测 `make run` 后，无头 Chrome 在 `http://127.0.0.1:8080/` 显示“已连接 · 版本 270c367 · schema v0”。同端口未知 API 返回 JSON 404。省略 `--web-dir` 时首页返回 404，健康检查和系统信息可用。
- 反向验证覆盖缺失首页、空白首页、错误的系统信息字段和进程退出码 17。冒烟脚本均以非零码退出并打印进程日志。
- 独立评审后复现了符号链接指向站点外文件仍返回 200 的问题。入口改用 `os.OpenRoot`，校验首页和托管资源时使用同一文件系统。另补测了首页修改时间相同的条件请求和无读取权限的资源。
