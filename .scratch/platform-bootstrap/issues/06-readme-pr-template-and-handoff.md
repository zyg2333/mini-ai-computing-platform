# 06: README、PR 模板与交付收尾

**What to build:** 新人克隆仓库后，按 README 能从零完成环境准备、开发、测试、构建和单端口运行。开 PR 时会自动带出模板，引导填写变更范围、关联需求、实际验证和已知局限（REQ-009）。

**Blocked by:** 04: 前端骨架与前后端连通（可以和 05 并行；README 中构建与运行部分的命令以 05 完成后的实际命令为准，05 合并后需要复核一次）

**Status:** ready-for-agent

规格：`.scratch/platform-bootstrap/spec.md`（文档同步、CI、Further Notes）

- [ ] README 说明环境要求（Go 1.27+、Node 24+），并说明 `go.mod` 与 `.nvmrc` 是 CI 实际使用的版本来源，推荐用 `nvm use`
- [ ] README 说明首次安装（`make deps`）、两个终端的开发方式（`make dev-api` 和 `make dev-web`）、单端口运行（`make run`）、检查（`make check`）、冒烟测试（`make smoke`）、重置本地数据库（`make db-reset`），以及通过 `make help` 查看全部命令
- [ ] README 说明当前状态：只完成了工程基线，尚无业务功能；并简要说明推迟的事项及原因
- [ ] 每条 README 命令都在干净的工作区实际执行过一次，结果与文档描述一致
- [ ] 新增 PR 模板，包含四个小节：变更范围、关联的需求或票据、实际执行的验证（命令和结果）、已知局限
- [ ] 在 PR 描述的验收清单中列出手动步骤：在 GitHub 上为 `main` 开启"合并前必须通过 CI"，并标注是否已完成
- [ ] 核对架构文档 §1、§3、§4、§5 和目录规划中，由 01 到 05 写入的内容与最终实现一致，删除失效的表述
