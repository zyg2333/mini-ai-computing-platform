# 02: 迁移器与 schema 版本

**What to build:** 平台启动时自动把数据库升级到程序已知的最新 schema 版本，启动日志显示当前的 schema 版本（本功能没有业务迁移，所以是 0）。如果数据库版本高于程序已知的版本，拒绝启动。开发者可以用 `make db-reset` 清空本地数据库。

**Blocked by:** 01: 后端骨架与 CI

**Status:** ready-for-agent

规格：`.scratch/platform-bootstrap/spec.md`（存储 · 迁移器；测试接缝 4）

- [ ] 迁移文件是三位编号、连续递增的 SQL 文件，通过 `go:embed` 编译进程序（注意：这和规格中推迟的"前端产物 go:embed"无关）
- [ ] 存储模块的打开函数接收一个迁移文件系统（`fs.FS`）；打开后按编号执行尚未执行的迁移，每个迁移与 `PRAGMA user_version = N` 在同一事务中执行
- [ ] 只能前进，不写回退；`user_version` 大于已知最大编号时，打开失败并返回明确错误
- [ ] 存储对象提供读取 schema 版本的方法，启动摘要日志中包含 `schemaVersion`
- [ ] 正式迁移目录中没有任何业务迁移，全新数据库启动后的 schema 版本为 0
- [ ] 测试（接缝 4，用 `fstest.MapFS` 构造迁移）：按顺序执行，`user_version` 等于最后一个迁移的编号；再次打开时不重复执行；某个迁移失败时整体回滚，版本号不前进；数据库版本高于已知最大版本时拒绝打开
- [ ] Makefile 新增 `db-reset`，删除 `.local/data/` 下的数据库及其 WAL 文件
- [ ] 架构文档 §3 补充迁移规则：编号文件、`user_version`、只能前进、版本超前时拒绝打开；迁移文件在所属 PR 合并到 `main` 之前可以修改，合并之后只能新增迁移
