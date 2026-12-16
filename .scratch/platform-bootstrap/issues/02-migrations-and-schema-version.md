# 02: 迁移器与 schema 版本

**What to build:** 平台启动时自动把数据库升级到程序已知的最新 schema 版本，启动日志显示当前的 schema 版本（本功能没有业务迁移，所以是 0）。如果数据库版本高于程序已知的版本，拒绝启动。开发者可以用 `make db-reset` 清空本地数据库。

**Blocked by:** 01: 后端骨架与 CI

**Status:** resolved

规格：`.scratch/platform-bootstrap/spec.md`（存储 · 迁移器；测试接缝 4）

- [x] 迁移文件是三位编号、连续递增的 SQL 文件，通过 `go:embed` 编译进程序（注意：这和规格中推迟的"前端产物 go:embed"无关）
- [x] 存储模块的打开函数接收一个迁移文件系统（`fs.FS`）；打开后按编号执行尚未执行的迁移，每个迁移与 `PRAGMA user_version = N` 在同一事务中执行
- [x] 只能前进，不写回退；`user_version` 大于已知最大编号时，打开失败并返回明确错误
- [x] 存储对象提供读取 schema 版本的方法，启动摘要日志中包含 `schemaVersion`
- [x] 正式迁移目录中没有任何业务迁移，全新数据库启动后的 schema 版本为 0
- [x] 测试（接缝 4，用 `fstest.MapFS` 构造迁移）：按顺序执行，`user_version` 等于最后一个迁移的编号；再次打开时不重复执行；某个迁移失败时整体回滚，版本号不前进；数据库版本高于已知最大版本时拒绝打开
- [x] Makefile 新增 `db-reset`，删除 `.local/data/` 下的数据库及其 WAL 文件
- [x] 架构文档 §3 补充迁移规则：编号文件、`user_version`、只能前进、版本超前时拒绝打开；迁移文件在所属 PR 合并到 `main` 之前可以修改，合并之后只能新增迁移

## Comments

- `9d979fc` 实现迁移器、启动摘要中的 `schemaVersion` 和 `make db-reset`。`2aac57d` 和 `045481b` 修复并发启动时的版本回退、重复迁移和新库锁冲突问题，并补充版本上限和文件名校验。
- 本地 `make check` 通过。使用临时 SQLite 文件验证了按序升级、重启跳过已执行迁移、并发打开和拒绝超前版本。迁移失败时，当前文件的全部变更回滚，之前已提交的迁移和版本号保留。
- 实测正式二进制在新库上输出 `schemaVersion=0`，带一份测试迁移的临时构建升级和重启后均输出 `schemaVersion=1`。在临时目录连续执行两次 `make db-reset`，仅删除默认数据库及其 `-wal`、`-shm` 文件。
