# 03: 契约、`/api/system` 与错误格式

**What to build:** 调用方请求 `GET /api/system` 能拿到平台版本和 schema 版本。所有 `/api/*` 的错误都使用统一的 JSON 格式：未知路径返回 `NOT_FOUND`，方法错误返回 `METHOD_NOT_ALLOWED`，服务端异常返回 `INTERNAL`，并且不泄露内部信息。`api/openapi.yaml` 正式定义这些接口，真实路由的响应在测试中按契约校验。

**Blocked by:** 02: 迁移器与 schema 版本

**Status:** resolved

规格：`.scratch/platform-bootstrap/spec.md`（HTTP 层、错误响应格式、契约与生成；测试接缝 3）

- [x] `api/openapi.yaml` 使用 OpenAPI 3.0.3，定义 `GET /healthz`、`GET /api/system`、错误结构 `{code, message, details?}`，以及错误码枚举 `NOT_FOUND`、`METHOD_NOT_ALLOWED`、`INTERNAL`
- [x] `GET /api/system` 返回 `{"version": string, "schemaVersion": integer}`；版本号默认为 `dev`，可以通过构建参数注入
- [x] HTTP 层通过一个只有"Ping 数据库"和"读取系统信息"两个方法的小接口依赖存储模块
- [x] API 前缀为 `/api`，不加版本号；未知的 `/api/*` 返回 JSON 404 `NOT_FOUND`；路径存在但方法错误时返回 JSON 405 `METHOD_NOT_ALLOWED`，而不是标准库默认的纯文本 405
- [x] panic 恢复中间件返回 500 `INTERNAL` 和通用提示，详细信息只写入日志
- [x] 请求日志中间件每个请求只记一行（方法、路径、状态码、耗时）：成功记为 debug，4xx 记为 info，5xx 记为 error，错误详情写在同一行
- [x] 契约测试（接缝 3）：用一张测试表通过组装好的处理器请求 `/healthz` 200、`/api/system` 200、未知的 `/api` 路径 404、方法错误 405，每条响应都用 `kin-openapi`（仅测试依赖）按契约校验状态码、Content-Type 和响应体
- [x] 契约中有操作不在测试表里时，测试失败
- [x] 测试：注入一个会 panic 的假实现时，`/api/system` 返回 500 `INTERNAL`，响应体中不包含内部错误文本
- [x] 架构文档 §4 补充错误格式的原则（`code` 为枚举、不解析 `message`、`details` 放结构化信息、仅用于 `/api/*`），以及 `/api` 不加版本号

## Comments

- 实现前 HEAD 为 `99ade4042d0adbbdc541fc3ae8bbf554da6440ec`。`5178924` 实现系统信息接口、JSON 错误、单行请求日志和契约测试。内部评审修复后的代码 HEAD 为 `4946a2e9d735aac12b445c09743b91dcb299d239`。
- 评审后在 API 子路由外层统一处理 404 和 405，保留路由器计算的 `Allow`。重复斜线和点段路径直接返回 JSON 404。契约测试会拒绝缺少 JSON 响应结构的定义。
- 本地 `make check`（含 `go test -race ./...`）和 `go mod tidy -diff` 通过。`go list -deps ./cmd/platform` 确认正式程序不依赖 `kin-openapi`。实测默认构建和 `-ldflags "-X main.version=probe-03"` 构建分别返回 `dev` 和 `probe-03`，新库均返回 `schemaVersion=0`。临时库迁移一次后接口返回 1。
- 已验证关闭数据库和注入 panic 时，系统接口仅返回通用的 `INTERNAL`，具体错误写入同一行请求日志。另在临时副本中逐项添加漏测方法和路径、删除状态码或响应结构、改错字段类型或媒体类型，六次均触发契约测试失败。
