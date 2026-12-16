# 05: 同端口托管与冒烟测试

**What to build:** 评审人执行 `make run` 一条命令，就能在同一个端口打开页面并看到"已连接"，满足 REQ-017 的单端口要求。`make smoke` 用真实的二进制和构建产物自动验证这条链路，CI 在每次 PR 时运行它。

**Blocked by:** 04: 前端骨架与前后端连通

**Status:** ready-for-agent

规格：`.scratch/platform-bootstrap/spec.md`（进程入口、HTTP 层、Makefile、CI；测试接缝 1、2、3）

- [ ] 新增 `--web-dir` 参数，默认为空（只提供 API）；指定的目录中没有 `index.html` 时，`run` 返回错误并拒绝启动
- [ ] 静态托管的处理函数接收一个 `fs.FS`，而不是目录路径；进程入口传入 `os.DirFS(webDir)`，这样以后如果改用 `go:embed`，只需替换数据来源，处理函数和测试都不用改
- [ ] `/api/*` 和 `/healthz` 优先于静态托管匹配；缺失的静态资源返回标准库默认的 404；不提供 SPA 回退
- [ ] 启动摘要日志中包含 `web-dir`
- [ ] 测试（接缝 3，用 `fstest.MapFS` 构造静态文件）：`/` 返回 `index.html`；缺失的资源返回 404；未知的 `/api/*` 仍然返回 JSON 404，而不是 HTML
- [ ] 测试（接缝 2）：`--web-dir` 指向的目录缺少 `index.html` 时，`run` 返回错误
- [ ] `make build` 先构建前端到 `web/dist/`，再编译 `.local/bin/platform`，并用 `-ldflags` 注入 git 版本描述
- [ ] `make run` 先构建，再用 `--web-dir web/dist` 启动；`make clean` 删除 `.local/bin/` 和 `web/dist/`
- [ ] 冒烟脚本（接缝 1）在临时端口启动构建出的二进制，用 curl 检查 `/healthz` 返回 200、`/api/system` 返回 JSON、`/` 返回首页 HTML，然后发送 SIGTERM，确认进程以 0 退出；任一步失败时以非零码退出，并打印进程日志；由 `make smoke` 调用
- [ ] `make check` 不包含冒烟测试；CI 在 `make check` 之后运行 `make smoke`
- [ ] 目录规划补充冒烟脚本和 `.nvmrc` 的归属；说明参数解析暂时放在进程入口，REQ-012 需要拓扑配置时再建立独立的配置模块
