## 变更范围

- 建立 Go 服务和 SQLite 迁移机制，提供健康检查、系统信息、统一的 API 错误响应和优雅退出。
- 用 OpenAPI 生成前端类型并校验 Go 响应。React 状态页在开发时通过 Vite 代理访问后端，构建后由 Go 在同一端口托管。
- 本地与 CI 共用安装、检查和冒烟命令。补充 README、PR 模板和架构、目录说明。

## 关联的需求或票据

- REQ-009、REQ-010，以及 REQ-017 的单端口启动和 REQ-019 的无集群检查。
- `.scratch/platform-bootstrap/spec.md` 及 `.scratch/platform-bootstrap/issues/` 下的 01–06 号工单。

## 实际执行的验证

在 Linux 上全新克隆 `c729c0f`，使用 Go 1.27.5 和 Node.js 24.14.1。运行 `make check` 和 `make test` 时设置 `GOFLAGS=-count=1`，禁用 Go 测试结果缓存。

**验收清单**

- [x] `make help` 列出全部命令，`make deps` 按锁文件安装前端依赖。
- [x] `make run` 后，无头 Chrome 在 8080 端口显示“已连接 · 版本 c729c0f · schema v0”。首页、`/healthz`、`/api/system` 均返回 200。
- [x] 停服后执行 `make db-reset` 删除默认库，再用 `make dev-api` 启动，自动重建空库。
- [x] `make dev-web` 启动后，5173 端口的两个代理请求均返回 200。浏览器显示“已连接 · 版本 dev · schema v0”，停掉后端后显示“连接失败”。
- [x] `make gen` 无差异，`make build` 生成二进制与前端产物，`make test` 通过。
- [x] `make check` 和 `make smoke` 均以 0 退出，关键输出见下方。
- [ ] **手动验收（未完成）** 由仓库维护者在 GitHub 为 `main` 开启分支保护，要求合并前必须通过 CI（工作流 `CI` 的 `check` 任务）。本次未更改仓库设置。

<details>
<summary>make check 输出节选</summary>

```text
go vet ./...
go tool staticcheck ./...
npm --prefix web run lint
All matched files use Prettier code style!
> tsc --noEmit -p tsconfig.app.json && tsc --noEmit -p tsconfig.node.json
go test -race ./...
ok  	github.com/zyg2333/mini-ai-computing-platform/cmd/platform	1.068s
ok  	github.com/zyg2333/mini-ai-computing-platform/internal/httpapi	1.109s
ok  	github.com/zyg2333/mini-ai-computing-platform/internal/store	1.199s
npm --prefix web test
 Test Files  1 passed (1)
      Tests  9 passed (9)
make gen
npm --prefix web run gen
🚀 ../api/openapi.yaml → src/api/schema.d.ts [22.8ms]
git diff --exit-code -- web/src/api/schema.d.ts
```

</details>

<details>
<summary>make smoke 输出节选</summary>

```text
./scripts/smoke.sh .local/bin/platform web/dist
GET /healthz -> 200 application/json
GET /api/system -> 200 application/json
GET / -> 200 text/html; charset=utf-8
SIGTERM -> exit 0
```

</details>

## 已知局限

当前仅交付工程基线，尚无任务、节点和调度业务。容器构建留到交付阶段，浏览器端到端测试随业务控制台补齐。本次验证在本地完成，GitHub Actions 结果以 PR 上的实际运行记录为准。
