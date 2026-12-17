# 06: README、PR 模板与交付收尾

**What to build:** 新人克隆仓库后，按 README 能从零完成环境准备、开发、测试、构建和单端口运行。开 PR 时会自动带出模板，引导填写变更范围、关联需求、实际验证和已知局限（REQ-009）。

**Blocked by:** 04: 前端骨架与前后端连通（可以和 05 并行；README 中构建与运行部分的命令以 05 完成后的实际命令为准，05 合并后需要复核一次）

**Status:** resolved

规格：`.scratch/platform-bootstrap/spec.md`（文档同步、CI、Further Notes）

- [x] README 说明环境要求（Go 1.27+、Node 24+），并说明 `go.mod` 与 `.nvmrc` 是 CI 实际使用的版本来源，推荐用 `nvm use`
- [x] README 说明首次安装（`make deps`）、两个终端的开发方式（`make dev-api` 和 `make dev-web`）、单端口运行（`make run`）、检查（`make check`）、冒烟测试（`make smoke`）、重置本地数据库（`make db-reset`），以及通过 `make help` 查看全部命令
- [x] README 说明当前状态：只完成了工程基线，尚无业务功能；并简要说明推迟的事项及原因
- [x] 每条 README 命令都在干净的工作区实际执行过一次，结果与文档描述一致
- [x] 新增 PR 模板，包含四个小节：变更范围、关联的需求或票据、实际执行的验证（命令和结果）、已知局限
- [x] 在 PR 描述的验收清单中列出手动步骤：在 GitHub 上为 `main` 开启"合并前必须通过 CI"，并标注是否已完成
- [x] 核对架构文档 §1、§3、§4、§5 和目录规划中，由 01 到 05 写入的内容与最终实现一致，删除失效的表述

## Comments

- 实现前 HEAD 为 `450e2f960319a764a2261083d2b870a7575544ae`。内部评审后实现 HEAD 为 `db17a8c4476f1a25c21e5cc721ac926dfd3f6dd0`。规范和规格两项评审均无发现。
- 在干净克隆中逐条实测 README 命令。临时 nvm 环境用经官方 SHA-256 校验的缓存包执行 `nvm install`，`nvm use` 选中 Node.js 24.14.1。Go 版本为 1.27.5。
- `make run` 和双终端开发模式下，无头 Chrome 分别显示 Git 版本和 `dev`，均显示“已连接”和 `schema v0`。停止开发后端后页面显示“连接失败”。`make db-reset` 只在临时克隆中执行，重启后重建空库，原工作区数据库校验值未变。
- 在实现提交的全新克隆中复跑 `make deps`、`make check` 和 `make smoke` 均通过。三个 Go 包的竞态测试和 9 个前端用例通过，生成类型无差异。首页和两个接口均返回 200，SIGTERM 后进程以 0 退出。
- [PR 描述草稿](../pr.md) 附有实际输出节选。GitHub 上为 `main` 配置合并前必须通过 CI 的步骤标为未完成，留给仓库维护者操作。
- 独立评审后复核了验证记录。原草稿引用 `450e2f9` 的首轮输出，上述全新克隆复跑对应 `db17a8c`。现已在 `c729c0f` 的全新克隆中重新执行 `make deps`、`make check`、`make smoke` 和浏览器验证，草稿改用本轮结果。Go 竞态测试禁用结果缓存，三个包均通过。
