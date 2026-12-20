# 07: 演示脚本

**What to build:** 面试官执行 `make demo`，脚本就会各用一个空库，连续跑完 §3 的六个必测场景和独立碎片示例，每一步打印预期和实际，全部一致时退出码为 0。面试官也可以让脚本驱动一个自己用空库启动的平台，一边看浏览器一边执行六场景，包括页面上做不了的 AC-05 和 AC-06。如果平台已有数据、拓扑或策略不是默认的，脚本会拒绝执行，不写入任何数据。

**Blocked by:** 01（README 按原题清单重构）

**Status:** resolved

规格：`.scratch/baseline-release/spec.md`（演示脚本、文档同步；验收例 5、6、7；用户故事 17–20）

- [x] 新增 Node 脚本和 `make demo`，只用 Node 内置的 `fetch`，不依赖 jq 和 curl；访问本机平台时不受代理环境变量影响
- [x] 默认模式：每个场景各用一个临时数据库和本机临时端口启动平台（缺少二进制或首页时，沿用 `make e2e` 的做法先构建），结束后停止平台、清理临时目录；中断时也要清理
- [x] `--url` 模式：开始前检查任务总数为 0、拓扑为默认拓扑、策略为默认组合，任一条件不满足就说明原因、以非零码退出，不写入任何数据。一次只执行一个场景，默认为六场景，`--scenario fragmented` 选择碎片示例
- [x] AC-01 至 AC-04：每一步核对任务状态、放置的节点和槽位、全局空闲和各节点空闲
- [x] AC-05 逐步核对：
  - 重复完成 A：`changed=false`，全局空闲 3 个，C 仍占 node-a 槽位 0
  - 首次取消 C：`changed=true`，C 为已取消，全局空闲 4 个
  - 重复取消 C：`changed=false`，全局空闲 4 个，B 仍在 node-b 槽位 0–1 运行
- [x] AC-06 核对：
  - 申请 0 个 GPU：返回 400，错误码 `INVALID_ARGUMENT`，字段为 `requestedGpus`
  - 对不存在的任务执行完成和取消：都返回 404，错误码 `TASK_NOT_FOUND`（不能只看状态码，路由层的未知路径也返回 404）。使用一个与 A、B、C 都不同的规范小写 UUID v4；非规范的 ID 会在查询数据库之前就被判为不存在，测不到真正的查询路径
  - 每次非法操作之后，任务总数、已有任务的状态和资源归属都不变
- [x] 碎片示例：三个各申请 2 个 GPU 的任务依次落在 node-b、node-a、node-a；完成前两个后两节点各空闲 2 个；提交申请 4 个 GPU 的任务，结果为排队，排队原因为资源碎片，全局空闲 4 个，单节点最多空闲 2 个
- [x] 每一步打印一行：场景编号、操作、预期、实际；不一致时打印差异并以非零码退出
- [x] 不进 `make check` 和 CI，也不为脚本写单元测试
- [x] README 写明两种用法，并说明 `--url` 需要空库；使用指南的走查中提到 AC-05、AC-06 可以用脚本演示
- [x] 架构文档 §5 补一行演示脚本；验证对照表若已存在，在 §3 场景的行中补上演示命令（层级写“人工”）
- [x] 人工执行验收例 5（在设置了 `http_proxy` 的环境中）、验收例 6（分别用非空库、非默认拓扑、非默认策略各验证一次）、验收例 7（用空库启动，开着浏览器），命令和观察结果追加到本票 Comments
- [x] 反例核对：临时改错一个预期值（不提交），脚本必须以非零码退出并打印差异，结果写入 Comments
- [x] `make check` 通过

## Comments

- 来自 01：`README.md` 完成度表的 `普通开发环境复现` 行当前注明“Docker 路径与一键演示脚本未开始”，`## 已知限制与未完成项` 第 3 条包含一键六场景演示脚本尚未交付；`docs/guide.md` 的 `## 操作走查` 尚未提及脚本演示。交付演示脚本后，同步更新 README 两种用法、完成度表 `普通开发环境复现` 行（若 03 已交付则改为 `已完成`，否则保持 `部分完成` 仅保留 Docker 路径）、在已知限制中移除对应项（若 02/04/05 也已交付则整条移除），并在 `docs/guide.md` 的 `## 操作走查` 补充 AC-05、AC-06 的脚本演示说明。
- 来自 03：Docker 路径已交付。交付演示脚本时，把 README 的“普通开发环境复现”改为“已完成”，保留 Docker 和本地工具链入口，替换“一键演示脚本未开始”的说明。
- 来自 05：在 `docs/verification.md` 为 AC-01 至 AC-06 和独立碎片示例补充实际脚本路径与 `make demo`，层级写“人工”，注明不进 CI。保留 HTTP 与浏览器各自的覆盖范围。README 已知限制中“一键六场景演示脚本”现为独立条目，交付后删除整条并更新“普通开发环境复现”状态与入口。

- 验收例 5 通过。执行 `tmp=$(mktemp -d)` 和 `TMPDIR="$tmp" env http_proxy=http://127.0.0.1:1 HTTP_PROXY=http://127.0.0.1:1 no_proxy= NO_PROXY= NODE_USE_ENV_PROXY=1 make demo`。六场景 10 步、独立碎片示例 6 步均逐行显示预期和实际，退出 0。AC-05 的 `changed` 依次为 false、true、false，全局空闲 3、4、4。AC-06 返回 400 `INVALID_ARGUMENT`（`requestedGpus`）和两次 404 `TASK_NOT_FOUND`，三项任务及槽位不变。碎片示例中 X 因 `FRAGMENTED` 排队，两节点各空闲 2 个。`rmdir "$tmp"` 成功，未找到本次平台进程。
- 验收例 6、7 使用 `tmp=$(mktemp -d)` 和 `.local/bin/platform --web-dir web/dist --addr 127.0.0.1:0 --db "$tmp/platform.db"` 启动，每次新实例另建临时目录。将启动日志中的 `addr` 加上 `http://` 作为 `$url`，另一个进程执行 `node scripts/demo.mjs --url "$url"`。各实例验证后均已停止并清理。
- 验收例 7 通过。用 Playwright 打开无头 Chromium，保持控制台开启，初始全局空闲 6。六场景退出 0，无手动刷新，约 4.9 秒后页面显示全局空闲 4、A 已完成、C 已取消、B 在 node-b 槽位 0–1 运行。另起空实例执行 `node scripts/demo.mjs --url "$url" --scenario fragmented`，仅输出碎片示例 6 步，退出 0。
- 验收例 6 通过。在验收例 7 的三任务平台再次执行六场景，提示需要空库。另用空库分别追加 `--nodes node-a:2,node-b:2`、`--queue-policy strict-fifo`、`--placement first-fit` 启动，分别提示拓扑或策略不符。四次均退出 1。逐次比较执行前后 `GET /api/tasks` 的总数、ID、名称、状态与放置，以及 `GET /api/cluster` 的完整响应，均无变化。
- 反例通过。执行 `sed 's/totalFree: a + b/totalFree: 9/' scripts/demo.mjs | node --input-type=module`，只改标准输入中的预期。AC-01 显示预期空闲 9、实际 2，打印 `totalFree` 差异后退出 1，未继续提交 B，无残留。
- 在临时项目副本中分别移除二进制、首页或两者，`make demo` 均自动构建并跑完 16 步。内部审查后将直连设置移至构建之后，复测确认 `make build` 继承原有 `no_proxy`。非 JSON 的 HTTP 405 和查询返回的 404 均能打印步骤、预期及实际状态。提前关闭输出管道曾导致平台与目录残留，修复后退出 1 并清理。AC-01 后向脚本发送 SIGINT、SIGTERM、SIGHUP 分别退出 130、143、129，均无残留。
- `make check` 通过，含 Go 竞态测试、89 项前端测试、24 项脚本测试、E2E 启动脚本中断测试和生成类型差异检查。另跑 `node --check scripts/demo.mjs` 及 TypeScript 的 `--checkJs` 检查通过。演示未加入 `make check` 或 CI。
- 留给 08（已同步至目标工单）：合入前核对 README“普通开发环境复现”已标为“已完成”，演示脚本入口及使用指南链接可打开。打标签后按验收例 8 核对验证对照表新增的六场景与碎片示例两行，确认标签内有 `scripts/demo.mjs` 和 `make demo`，两行均为人工演示，不计入 CI。
