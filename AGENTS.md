# Mini AI Computing Platform

轻量级 GPU 任务管理与调度平台，采用 Go 模块化单体和 React SPA。

## Project context

按当前任务选择性阅读相关文档，无需默认加载全部内容。

- [Requirements](docs/requirements.md) — 涉及项目范围、需求或验收标准时阅读。
- [Architecture](docs/architecture.md) — 涉及架构决策、模块依赖或跨模块行为时阅读。
- [Project Structure](docs/project-structure.md) — 新增模块或调整目录结构时阅读。

目录按需创建，规划中的文件名允许调整。

需求访谈或评估设计方案时，可按需查阅 `.local/references/PROJECT_CHARTER.md` 中的相关章节。
该文件仅提供设计背景和讨论建议，不具有约束力，缺失时可跳过。

现有需求定义项目的交付基线，不限制后续学习、实验和功能扩展。
对于明确的实验性任务，按用户指定的目标和范围开展工作，无需预先修改正式需求或架构文档。

## Agent skills

### Issue tracker

Issues live as local markdown files under `.scratch/<feature>/`. See `docs/agents/issue-tracker.md`.

### Triage labels

Default vocabulary: `needs-triage`, `needs-info`, `ready-for-agent`, `ready-for-human`, `wontfix`. See `docs/agents/triage-labels.md`.

### Domain docs

Single-context: one `GLOSSARY.md` and `docs/adr/` at the repo root. See `docs/agents/domain.md`.

## Engineering conventions

- HTTP 契约统一维护在 `api/openapi.yaml`，禁止手动编辑生成的类型。
- 默认开发与测试不依赖 Kubernetes 集群或真实 GPU。
- 需求、模块职责或架构决策发生变化时，同步更新相关文档。

## Experiment artifacts

- 禁止将 `.local/reports/` 用作临时工作目录。
- 一次性实验文件使用临时目录，正式复现流程不得依赖临时文件。
- 任务结束前检查本次新增的文件，包括 Git 忽略的文件。清理临时产物，保留原始证据，并核验证据引用和复现入口。

## Commit messages

遵循 Conventional Commits 1.0.0，格式为 `type(scope): 摘要`。

- type 使用 feat、fix、docs、refactor、test、perf、build、ci 或 chore。
- scope 使用小写模块名，跨模块时可省略。
- 摘要使用中文，动词开头，简明描述具体变更。
- 破坏性变更在冒号前添加 `!`。

示例：`feat(scheduler): 实现 Best Fit 节点放置策略`