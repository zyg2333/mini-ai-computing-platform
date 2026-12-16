# 04: 前端骨架与前后端连通

**What to build:** 开发者在两个终端分别运行 `make dev-api` 和 `make dev-web`，打开 Vite 页面后，看到"已连接 · 版本 · schema v0"。停掉后端后，页面显示连接失败。前端通过由契约生成的类型调用后端，`make check` 同时覆盖前端检查，并检查生成文件是否最新。

**Blocked by:** 03: 契约、`/api/system` 与错误格式

**Status:** ready-for-agent

规格：`.scratch/platform-bootstrap/spec.md`（前端、契约与生成、代码检查与工具链、Makefile、CI；测试接缝 5）

- [ ] 用 Vite 建立 React + TypeScript（strict）应用，引入 TanStack Query，包管理器用 npm 并提交 `package-lock.json`；不引入 Ant Design、React Router 和状态管理库
- [ ] 根目录 `.nvmrc` 固定为 `24.14.1`；`package.json` 的 `engines.node` 为 `>=24`
- [ ] 用 `openapi-typescript` 从契约生成前端类型并提交到仓库；用 `openapi-fetch` 调用接口，外面再包一层手写封装，负责把错误转成统一的格式
- [ ] App 根组件从外部接收 API 客户端（props 或 context），不在模块加载时创建全局客户端
- [ ] 系统状态组件通过基于 TanStack Query 的 hook 调用 `/api/system`，显示加载中、已连接（版本与 schema 版本）、连接失败三种状态
- [ ] 接口地址一律使用相对路径；Vite 开发服务器把 `/api` 和 `/healthz` 代理到 `http://localhost:8080`
- [ ] 测试（接缝 5）：用 Vitest、React Testing Library 和 jsdom 渲染 App，注入由桩 `fetch` 构造的客户端，QueryClient 关闭重试，覆盖三种显示状态
- [ ] 保留 Vite 模板自带的 ESLint 配置（含 react-hooks），加默认配置的 Prettier；ESLint 不加入格式类插件；生成的类型文件不参与 ESLint 和 Prettier 检查
- [ ] 前端的具体操作写在 `package.json` 的 scripts 中，Makefile 只调用它们；新增 `deps`、`dev-web`、`gen`、`fmt`
- [ ] `make lint` 增加 ESLint、`prettier --check`、`tsc --noEmit`；`make test` 增加 Vitest；`make check` 增加生成文件检查（重新生成后执行 `git diff --exit-code`）
- [ ] CI 按 `.nvmrc` 安装 Node 并缓存 npm（缓存依据前端锁文件），在 `make check` 之前运行 `make deps`
- [ ] 架构文档 §1 把 TypeScript、Vite、TanStack Query、openapi-typescript、openapi-fetch 改为"已定"，Ant Design 仍为"推荐"
