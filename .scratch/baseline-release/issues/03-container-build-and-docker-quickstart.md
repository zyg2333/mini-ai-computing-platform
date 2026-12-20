# 03: 容器构建与 Docker 快速开始

**What to build:** 只装了 Docker 的面试官，照着 README 的命令（不超过三条，不依赖 make）就能构建镜像，并带命名卷启动平台。顶栏显示构建时传入的版本；删除容器后用同一条命令重新启动，之前提交的任务还在。开发者也可以用 `make image` 构建同一个镜像，版本号自动取自 Git。

**Blocked by:** 01（README 按原题清单重构）

**Status:** ready-for-agent

规格：`.scratch/baseline-release/spec.md`（容器构建、文档同步；验收例 3；用户故事 12–14、16）

- [ ] 多阶段构建：Node 阶段按锁文件安装依赖并构建前端；Go 阶段以 `CGO_ENABLED=0` 构建静态二进制；运行镜像用 distroless 的 `nonroot` 变体，只包含二进制和前端构建产物
- [ ] 运行镜像默认监听 `:8080`，数据库在 `/data/platform.db`，为 `/data` 声明卷。镜像中预先建好 `/data` 并交给 nonroot 用户，新的命名卷可以直接写入。静态资源沿用静态目录参数
- [ ] 默认拓扑、执行模式和策略与本地相同；在 `docker run` 的镜像名后追加启动参数可以覆盖（如非默认拓扑）
- [ ] 版本通过构建参数传入，不传时为 `dev`。构建上下文不包含 `.git`、`node_modules`、本地产物和构建输出
- [ ] 新增 `make image`：用 `git describe --tags --always --dirty` 作为版本，构建固定名称的镜像
- [ ] README 快速开始的 Docker 路径：给出不依赖 make 的 `docker build` 命令（含版本参数）和带命名卷的 `docker run` 命令，写明首页地址；说明停止后用同一命令重新启动，数据保留在命名卷中，以及如何删除卷来重置数据
- [ ] README 完成度表“普通开发环境复现”一行更新为包含 Docker 路径
- [ ] 不写基于 curl 的 HEALTHCHECK
- [ ] 架构文档 §5“容器交付（待实现）”一行改为已实现，注明运行镜像沿用静态目录；§1 的“静态资源最终打包方式”仍为待定
- [ ] 目录规划 §2 的 Dockerfile 去掉“[选]”标记
- [ ] 本地预演验收例 3（检出当前提交，原样复制 README 的命令）：顶栏版本等于传入的版本，`/healthz` 返回 200；提交一个任务后停止并删除容器，再用同一命令启动，任务仍在；`docker stop` 后退出码为 0。命令、观察结果和镜像大小追加到本票 Comments。打标签后的正式验收在 08 进行
- [ ] 核对规格待实测项中的“nonroot 能否写入新命名卷”“以 PID 1 运行时 SIGTERM 能否正常退出”，结果写入 Comments
- [ ] `make check` 通过，并且仍不依赖 Docker
