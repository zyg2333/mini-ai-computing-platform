# 06: 容器冒烟接入 CI

**What to build:** 每个 PR 的 CI 都会构建镜像并做一次黑盒容器冒烟。Dockerfile、版本参数或数据卷配置一旦出错，CI 立刻变红。开发者在本地用 `make smoke-image` 能复现同样的检查，不必反复推送。

**Blocked by:** 03（容器构建与 Docker 快速开始）

**Status:** resolved

规格：`.scratch/baseline-release/spec.md`（容器冒烟、文档同步；验收例 4；用户故事 35–37）

- [x] 新增 `make smoke-image`，对 `make image` 构建的镜像做检查，只从容器外部通过 HTTP 和 Docker 命令观察：
  - 在本机临时端口启动容器，挂一个本次专用的命名卷
  - `/healthz` 和 `/api/system` 返回 200，`/api/system` 的版本等于构建时传入的版本
  - `/` 返回 200，内容与本地前端构建产物的首页一致（前提不成立时，按规格的备选判据检查应用根节点，并在 Comments 记录）
  - 提交一个任务后执行 `docker stop`，在删除容器之前读取容器自身记录的退出码，必须为 0。`docker stop` 命令本身成功，不能证明平台是正常退出的
  - 删除这个容器，保留命名卷，用同一镜像和同一卷新建容器；等健康检查恢复后按原任务 ID 查询，任务仍然存在
  - 无论成功还是失败，都删除本次的容器和命名卷；失败时输出容器日志
- [x] 请求本机地址时不经过代理（沿用现有冒烟脚本的做法）；在设置了 `http_proxy` 的环境中运行通过
- [x] 反例核对：临时把数据库路径改到卷外（不提交），`make smoke-image` 必须在重建容器这一步失败；把版本参数去掉，必须在版本这一步失败。两次结果追加到 Comments
- [x] 工作流在浏览器测试之后运行 `make image` 和 `make smoke-image`。按本地 `make smoke-image` 的耗时估算 CI 总时长，接近 10 分钟上限时调高上限，估算写入 Comments
- [x] 本票只在本地验证，CI 实测不在本票完成范围内：工作流只在 PR 和 `main` 的 push 上触发，而 07 只在最后开一个 PR。PR CI 的绿灯、实测耗时和首页比对前提，在 08 合入前验证
- [x] `make check` 不依赖 Docker，保持不变
- [x] 架构文档 §5 补一行容器冒烟；目录规划 §2 中 `scripts/` 的说明补上容器冒烟
- [x] README 测试方法补上 `make smoke-image`；在验证对照表 REQ-017 一行补上容器冒烟（对照表尚未建立时，在 Comments 中留给 05）

## Comments

- 来自 03：容器冒烟可复用 Makefile 的 `$(IMAGE)`（mini-ai-computing-platform）和 `$(GIT_VERSION)`（在配方的 shell 中求值），映射容器端口 8080，挂专用命名卷到 `/data`。预演中重建后立即请求曾遇到连接重置（curl 56），两次启动都要在有限时间内轮询 `/healthz` 至 200，覆盖拒绝连接和连接重置。
- 来自 03：上文的 `GIT_VERSION` 已更名为 `GIT_VERSION_SHELL_EXPR`。在 Makefile 配方中用 `version=$(GIT_VERSION_SHELL_EXPR) || exit 1` 取值，后续命令在同一 shell 中用 `"$$version"` 读取版本。
- 来自 05：在 `docs/verification.md` 的 REQ-017 下另加容器冒烟行，保留 `make smoke` 的本机检查。列出实际脚本路径、`make image` 与 `make smoke-image`、HTTP 层级和 Docker 等前提，说明版本、首页、正常退出及保留命名卷重建后的任务查询。同步更新 README 的测试方法和 CI 步骤。
- 本地按 CI 顺序复跑 `make check`、`make smoke`、`make e2e`、`make image` 和 `http_proxy=http://127.0.0.1:1 no_proxy= NO_PROXY= make smoke-image`，全部通过。`make check` 仍不调用 Docker，包含 Go 竞态测试、89 项前端测试、24 项脚本测试、中断测试和生成类型差异检查。
- 两次启动的 `/healthz` 均返回 200。首次启动的 `/api/system` 和 `/` 返回 200，版本与 `git describe --tags --always --dirty` 一致，首页与 `make smoke` 生成的 `web/dist/index.html` 逐字节一致。提交任务返回 201，`docker stop` 后读取容器退出码为 0。删除容器、用同一镜像和命名卷新建容器后，按原 ID 查询返回 200，响应中的任务 ID 一致。
- 反例均使用独立镜像标签，通过 `make smoke-image IMAGE=...` 验证，未修改仓库内的 Dockerfile。临时将数据库移到 `/tmp/platform.db` 后，提交和正常退出通过，重建后健康检查返回 200，原任务查询返回 404，输出了两个容器的日志。省略构建参数 `VERSION` 后，系统信息返回 `dev`，版本比对失败。另将停止信号设为 SIGKILL，`docker stop` 成功但容器退出码为 137，脚本拒绝通过。三次 `make` 均返回 2。
- 内部审查发现 Docker 已创建资源、客户端未返回标识时可能遗漏清理。已改为按本次专用标签查回资源。分别在真实创建卷和容器后模拟丢失返回值，修复后均保留失败码 125，无残留。并发运行和 TERM 中断也已验证。本次容器、命名卷和测试镜像均已清理。
- 本地 Go 构建与静态检查使用空缓存时，`make check` 用时约 128 秒，`make smoke` 与 `make e2e` 合计约 5 秒。修复后 `make image` 用时 11.73 秒（依赖和前端构建命中缓存），`make smoke-image` 用时 3.46 秒。以上合计约 2.5 分钟，为 CI 环境准备、依赖与 Chromium 安装、镜像冷构建和机器差异另估 3 至 4 分钟，总计约 6 分钟，保留 10 分钟上限。
- 留给 08（已同步至目标工单）：合入前确认 PR CI 为绿，记录整个作业及 `make image`、`make smoke-image` 各自耗时。总时长接近 10 分钟时调高上限。核实 CI 中首页能否与 `web/dist/index.html` 逐字节比对。若同一提交的两份构建产物确实不一致，按规格改查应用根节点并复跑，在 Comments 记录原因和结果。
