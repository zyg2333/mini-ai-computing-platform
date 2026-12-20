# 03: 容器构建与 Docker 快速开始

**What to build:** 只装了 Docker 的面试官，照着 README 的命令（不超过三条，不依赖 make）就能构建镜像，并带命名卷启动平台。顶栏显示构建时传入的版本；删除容器后用同一条命令重新启动，之前提交的任务还在。开发者也可以用 `make image` 构建同一个镜像，版本号自动取自 Git。

**Blocked by:** 01（README 按原题清单重构）

**Status:** resolved

规格：`.scratch/baseline-release/spec.md`（容器构建、文档同步；验收例 3；用户故事 12–14、16）

- [x] 多阶段构建：Node 阶段按锁文件安装依赖并构建前端；Go 阶段以 `CGO_ENABLED=0` 构建静态二进制；运行镜像用 distroless 的 `nonroot` 变体，只包含二进制和前端构建产物
- [x] 运行镜像默认监听 `:8080`，数据库在 `/data/platform.db`，为 `/data` 声明卷。镜像中预先建好 `/data` 并交给 nonroot 用户，新的命名卷可以直接写入。静态资源沿用静态目录参数
- [x] 默认拓扑、执行模式和策略与本地相同；在 `docker run` 的镜像名后追加启动参数可以覆盖（如非默认拓扑）
- [x] 版本通过构建参数传入，不传时为 `dev`。构建上下文不包含 `.git`、`node_modules`、本地产物和构建输出
- [x] 新增 `make image`：用 `git describe --tags --always --dirty` 作为版本，构建固定名称的镜像
- [x] README 快速开始的 Docker 路径：给出不依赖 make 的 `docker build` 命令（含版本参数）和带命名卷的 `docker run` 命令，写明首页地址；说明停止后用同一命令重新启动，数据保留在命名卷中，以及如何删除卷来重置数据
- [x] README 完成度表“普通开发环境复现”一行更新为包含 Docker 路径
- [x] 不写基于 curl 的 HEALTHCHECK
- [x] 架构文档 §5“容器交付（待实现）”一行改为已实现，注明运行镜像沿用静态目录；§1 的“静态资源最终打包方式”仍为待定
- [x] 目录规划 §2 的 Dockerfile 去掉“[选]”标记
- [x] 本地预演验收例 3（检出当前提交，原样复制 README 的命令）：顶栏版本等于传入的版本，`/healthz` 返回 200；提交一个任务后停止并删除容器，再用同一命令启动，任务仍在；`docker stop` 后退出码为 0。命令、观察结果和镜像大小追加到本票 Comments。打标签后的正式验收在 08 进行
- [x] 核对规格待实测项中的“nonroot 能否写入新命名卷”“以 PID 1 运行时 SIGTERM 能否正常退出”，结果写入 Comments
- [x] `make check` 通过，并且仍不依赖 Docker

## Comments

- 来自 01：`README.md` 完成度表的 `普通开发环境复现` 行当前状态为 `部分完成`（注明“Docker 路径与一键演示脚本未开始”），`### Docker 路径` 标为未开始，`### 支持的环境` 中 Windows 说明提及“待 Docker 路径交付后”，`## 已知限制与未完成项` 第 2 条为“容器构建与 Docker 运行路径（未开始）”。交付容器构建后同步更新 `### Docker 路径`、`### 支持的环境` Windows 措辞、已知限制对应条目，以及完成度表 `普通开发环境复现` 行（若 07 尚未交付则继续保持 `部分完成` 仅保留一键演示脚本未开始；若 07 已交付则改为 `已完成`）。

- 验收例 3 本地预演通过。在仓库外用 `git clone --no-hardlinks --single-branch --no-tags . "$dir"` 检出实现提交，确认工作树干净，原样执行 README 的 `docker build --build-arg VERSION=v0.1.0 -t mini-ai-computing-platform .` 和 `docker run -d --name mini-ai -p 127.0.0.1:8080:8080 -v mini-ai-data:/data mini-ai-computing-platform`。Linux/amd64，Docker Engine 29.10.2，`docker image inspect --format '{{.Size}}' mini-ai-computing-platform` 返回 24,685,069 字节（约 23.54 MiB）。这里的 `v0.1.0` 是传入的示例版本。
- 首次启动前确认命名卷不存在。`docker top mini-ai -eo uid,pid,ppid,args` 中唯一进程为 UID 65532 的 `/platform`，其 PID 与 `docker inspect -f '{{.State.Pid}}' mini-ai` 一致，即容器 PID 1。`docker logs mini-ai` 显示数据库为 `/data/platform.db`，静态目录为 `/web/dist`。Chromium 打开 `http://localhost:8080/`，顶栏显示“已连接 · 版本 v0.1.0 · schema v1”、模拟模式、可运行优先和 Best Fit。默认节点容量为 4 和 2。
- `curl --noproxy '*' -fsS --retry 4 --retry-all-errors -w 'HTTP %{http_code}\n' http://localhost:8080/healthz` 就绪后返回 200。通过浏览器表单提交 `docker-demo`（1 GPU），POST 返回 201，任务 `bba02b94-ea12-4b76-9ad3-ba55545b5e14` 在 node-b 槽位 0 运行，确认 nonroot 可写新命名卷。
- 依次执行 `docker stop mini-ai`、`docker inspect -f '{{.State.ExitCode}}' mini-ai`、`docker rm mini-ai`，确认 PID 1 收到默认 SIGTERM 后正常退出，容器退出码为 0。原样重复上述 `docker run`，健康检查恢复 200 后，`curl --noproxy '*' -fsS -w 'HTTP %{http_code}\n' http://localhost:8080/api/tasks/bba02b94-ea12-4b76-9ad3-ba55545b5e14` 返回 200，任务 ID、RUNNING 状态、节点与槽位不变，Chromium 重新打开首页也能看到原任务。
- 再次停止、核对退出码并删除容器，执行 `docker volume rm mini-ai-data` 后用相同命令启动，`GET /api/tasks` 返回 `total=0`。三次停止均为 0，已清理本次容器、卷、测试镜像和临时克隆。
- `make image` 构建后，`/api/system` 的版本与 `git describe --tags --always --dirty` 一致。另用 `docker build -t mini-ai-computing-platform:dev-test .` 验证默认版本为 `dev`。两次在镜像名后追加 `--nodes node-a:8,node-b:4`，`/api/cluster` 均返回总容量 12。内部审查后统一了本地和镜像构建的版本取值，复测 `make image` 与 `make check` 通过，后者仍不依赖 Docker。
- 留给 06（已同步至目标工单）：容器冒烟可复用 Makefile 的 `$(IMAGE)`（mini-ai-computing-platform）和 `$(GIT_VERSION)`（在配方的 shell 中求值），映射容器端口 8080，挂专用命名卷到 `/data`。预演中重建后立即请求曾遇到连接重置（curl 56），两次启动都要在有限时间内轮询 `/healthz` 至 200，覆盖拒绝连接和连接重置。
- 留给 07（已同步至目标工单）：Docker 路径已交付。交付演示脚本时，把 README 的“普通开发环境复现”改为“已完成”，保留 Docker 和本地工具链入口，替换“一键演示脚本未开始”的说明。
- 留给 08（已同步至目标工单）：本次仅在实现提交上传入示例版本预演。打标签后仍需在干净克隆检出 `v0.1.0`，原样执行 README 两条 Docker 命令完成验收例 3。先确认端口 8080、容器名 `mini-ai` 和卷名 `mini-ai-data` 可用，重建时保留该卷，等健康检查恢复 200 后按原任务 ID 核对，结束时只清理本次资源。
- 留给 06（已同步至目标工单）：上文的 `GIT_VERSION` 已更名为 `GIT_VERSION_SHELL_EXPR`。在 Makefile 配方中用 `version=$(GIT_VERSION_SHELL_EXPR) || exit 1` 取值，后续命令在同一 shell 中用 `"$$version"` 读取版本。
