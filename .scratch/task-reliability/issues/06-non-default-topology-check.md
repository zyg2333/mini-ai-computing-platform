# 06: 非默认拓扑的 API 与浏览器检查

**What to build:** 评审人用一种节点名、节点数和容量都与默认不同的**拓扑**，经真实 HTTP 接口走一遍超限、放置、排队、完成和自动**放行**，确认业务和接口没有写死默认拓扑；再在浏览器中用同一拓扑手工检查一次资源视图和表格，留下截图。本票原则上只新增验证。若发现缺陷，保留可复现的失败用例；属于本规格重启路径的缺陷随相关实现修复，其他生产行为的缺陷另立修复票。

**Blocked by:** None (can start immediately)

**Status:** resolved

规格：`.scratch/task-reliability/spec.md`（验收例 9；用户故事 27–28）

- [x] HTTP 真实路由测试，拓扑为 `gpu-1:8,gpu-2:3,gpu-3:1`：
  - 申请 9 个：返回 400，错误为超出上限，上限为 8
  - 依次提交 J8（8 个）、J3（3 个）、J1（1 个），分别放到 gpu-1、gpu-2、gpu-3
  - 再提交 K（2 个）：K 排队，原因为总量不足，全局空闲 0 个
  - 资源视图显示 3 个节点，总容量 12
  - 完成 J3：K 放到 gpu-2 槽位 0–1
- [x] 浏览器手工检查：以同一拓扑启动平台，按上面的顺序操作，确认资源视图显示 3 个节点及各自容量，表格中的放置和排队原因与 API 一致。截图保存，供 07 收入证据文档；在本票 Comments 中写明启动命令和截图位置

## Comments

- 运行 `go test -race -count=1 -v ./internal/httpapi -run '^TestNonDefaultTopologyTaskLifecycle$'` 复现验收例 9。
- 前端依赖已安装时，从仓库根目录运行以下命令。用 Chromium 打开启动日志中 `addr` 对应的 HTTP 地址，按验收顺序操作。按 Ctrl+C 停止平台并清理临时目录。

  ```bash
  (
    set -e
    work=$(mktemp -d)
    trap 'rm -rf -- "$work"' EXIT
    go build -buildvcs=false -o "$work/platform" ./cmd/platform
    npm --prefix web run build -- --outDir "$work/dist"
    "$work/platform" --web-dir "$work/dist" --db "$work/platform.db" \
      --addr=127.0.0.1:0 --nodes=gpu-1:8,gpu-2:3,gpu-3:1
  )
  ```

- 通过 Playwright 在 Chromium 中逐步操作并核对截图。[J9 超限](../../../docs/evidence/task-reliability/limit.png)时页面显示单节点上限 8，任务表为空。[K 排队](../../../docs/evidence/task-reliability/queued.png)时三个节点分别由 J8、J3、J1 占满，总容量 12，排队原因为总量不足，全局空闲 0 个。[完成 J3 后 K 自动放行](../../../docs/evidence/task-reliability/admitted.png)，表格和资源视图与 API 一致。
- 留给 07：在 `docs/evidence/task-reliability.md` 的验收例 9 中按顺序引用 `docs/evidence/task-reliability/` 下的 `limit.png`、`queued.png`、`admitted.png`。最后一张图中，表单下方的“已排队”是 K 提交时的回执。任务表和节点占用显示完成 J3 后 K 已在 `gpu-2` 槽位 0–1 运行，全局空闲 1 个。
