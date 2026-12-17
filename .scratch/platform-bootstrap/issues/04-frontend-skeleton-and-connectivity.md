# 04: 前端骨架与前后端连通

**What to build:** 开发者在两个终端分别运行 `make dev-api` 和 `make dev-web`，打开 Vite 页面后，看到"已连接 · 版本 · schema v0"。停掉后端后，页面显示连接失败。前端通过由契约生成的类型调用后端，`make check` 同时覆盖前端检查，并检查生成文件是否最新。

**Blocked by:** 03: 契约、`/api/system` 与错误格式

**Status:** resolved

规格：`.scratch/platform-bootstrap/spec.md`（前端、契约与生成、代码检查与工具链、Makefile、CI；测试接缝 5）

- [x] 用 Vite 建立 React + TypeScript（strict）应用，引入 TanStack Query，包管理器用 npm 并提交 `package-lock.json`；不引入 Ant Design、React Router 和状态管理库
- [x] 根目录 `.nvmrc` 固定为 `24.14.1`；`package.json` 的 `engines.node` 为 `>=24`
- [x] 用 `openapi-typescript` 从契约生成前端类型并提交到仓库；用 `openapi-fetch` 调用接口，外面再包一层手写封装，负责把错误转成统一的格式
- [x] App 根组件从外部接收 API 客户端（props 或 context），不在模块加载时创建全局客户端
- [x] 系统状态组件通过基于 TanStack Query 的 hook 调用 `/api/system`，显示加载中、已连接（版本与 schema 版本）、连接失败三种状态
- [x] 接口地址一律使用相对路径；Vite 开发服务器把 `/api` 和 `/healthz` 代理到 `http://localhost:8080`
- [x] 测试（接缝 5）：用 Vitest、React Testing Library 和 jsdom 渲染 App，注入由桩 `fetch` 构造的客户端，QueryClient 关闭重试，覆盖三种显示状态
- [x] 保留 Vite 模板自带的 ESLint 配置（含 react-hooks），加默认配置的 Prettier；ESLint 不加入格式类插件；生成的类型文件不参与 ESLint 和 Prettier 检查
- [x] 前端的具体操作写在 `package.json` 的 scripts 中，Makefile 只调用它们；新增 `deps`、`dev-web`、`gen`、`fmt`
- [x] `make lint` 增加 ESLint、`prettier --check`、`tsc --noEmit`；`make test` 增加 Vitest；`make check` 增加生成文件检查（重新生成后执行 `git diff --exit-code`）
- [x] CI 按 `.nvmrc` 安装 Node 并缓存 npm（缓存依据前端锁文件），在 `make check` 之前运行 `make deps`
- [x] 架构文档 §1 把 TypeScript、Vite、TanStack Query、openapi-typescript、openapi-fetch 改为"已定"，Ant Design 仍为"推荐"

## Comments

- 实现前 HEAD 为 `575f85336fd6dca9efb050aae99894ac9798808e`。`f5b33d0` 实现前端骨架、契约客户端、开发代理和本地及 CI 检查。内部评审修复后的代码 HEAD 为 `9d92a32c7bce2817c49a4cb0cb4b08ee16147d46`。
- 页面在前台每 5 秒查询一次系统信息，单次请求超时为 3 秒。评审发现浏览器报告离线时默认会暂停查询，现已改为继续请求同源后端，并增加断开与恢复的回归测试。网络异常与代理空响应的用例共用提示断言。
- 本地 `make deps`、`make fmt`、`make check`（含 Go 竞态检测和 7 个 App 用例）、`npm --prefix web run build` 和 `actionlint` 均通过。临时副本中仅修改契约摘要后，`make check` 在生成文件比对处失败。拼错接口路径时，TypeScript 拒绝编译。
- 实测 `make dev-api` 和 `make dev-web`，经 Vite 请求 `/healthz` 与 `/api/system` 均返回 200。Chromium 桌面和窄屏下显示“已连接 · 版本 dev · schema v0”。停掉后端后同一标签页显示“连接失败”，重启后自动恢复。模拟浏览器 `offline` 事件后重复验证也通过。
