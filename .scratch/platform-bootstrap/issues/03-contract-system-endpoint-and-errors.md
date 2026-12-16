# 03: 契约、`/api/system` 与错误格式

**What to build:** 调用方请求 `GET /api/system` 能拿到平台版本和 schema 版本。所有 `/api/*` 的错误都使用统一的 JSON 格式：未知路径返回 `NOT_FOUND`，方法错误返回 `METHOD_NOT_ALLOWED`，服务端异常返回 `INTERNAL`，并且不泄露内部信息。`api/openapi.yaml` 正式定义这些接口，真实路由的响应在测试中按契约校验。

**Blocked by:** 02: 迁移器与 schema 版本

**Status:** ready-for-agent

规格：`.scratch/platform-bootstrap/spec.md`（HTTP 层、错误响应格式、契约与生成；测试接缝 3）

- [ ] `api/openapi.yaml` 使用 OpenAPI 3.0.3，定义 `GET /healthz`、`GET /api/system`、错误结构 `{code, message, details?}`，以及错误码枚举 `NOT_FOUND`、`METHOD_NOT_ALLOWED`、`INTERNAL`
- [ ] `GET /api/system` 返回 `{"version": string, "schemaVersion": integer}`；版本号默认为 `dev`，可以通过构建参数注入
- [ ] HTTP 层通过一个只有"Ping 数据库"和"读取系统信息"两个方法的小接口依赖存储模块
- [ ] API 前缀为 `/api`，不加版本号；未知的 `/api/*` 返回 JSON 404 `NOT_FOUND`；路径存在但方法错误时返回 JSON 405 `METHOD_NOT_ALLOWED`，而不是标准库默认的纯文本 405
- [ ] panic 恢复中间件返回 500 `INTERNAL` 和通用提示，详细信息只写入日志
- [ ] 请求日志中间件每个请求只记一行（方法、路径、状态码、耗时）：成功记为 debug，4xx 记为 info，5xx 记为 error，错误详情写在同一行
- [ ] 契约测试（接缝 3）：用一张测试表通过组装好的处理器请求 `/healthz` 200、`/api/system` 200、未知的 `/api` 路径 404、方法错误 405，每条响应都用 `kin-openapi`（仅测试依赖）按契约校验状态码、Content-Type 和响应体
- [ ] 契约中有操作不在测试表里时，测试失败
- [ ] 测试：注入一个会 panic 的假实现时，`/api/system` 返回 500 `INTERNAL`，响应体中不包含内部错误文本
- [ ] 架构文档 §4 补充错误格式的原则（`code` 为枚举、不解析 `message`、`details` 放结构化信息、仅用于 `/api/*`），以及 `/api` 不加版本号
