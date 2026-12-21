.PHONY: help deps dev-api dev-web build run image gen fmt lint test check bench-sched smoke smoke-image e2e demo db-reset clean

GO_FMT_DIRS := ./cmd ./internal
PLATFORM_BIN := .local/bin/platform
WEB_DIST := web/dist
IMAGE := mini-ai-computing-platform
GIT_VERSION_SHELL_EXPR = $$(git describe --tags --always --dirty)

help: ## 列出可用命令
	@awk 'BEGIN {FS = ":.*## "} /^[a-zA-Z0-9_-]+:.*## / {printf "  make %-12s %s\n", $$1, $$2}' $(MAKEFILE_LIST)

deps: ## 按锁文件安装前端依赖
	npm --prefix web ci

dev-api: ## 启动后端 API
	go build -o $(PLATFORM_BIN) ./cmd/platform
	$(PLATFORM_BIN)

dev-web: ## 启动 Vite 开发服务器
	npm --prefix web run dev

build: ## 构建前端并将 Git 版本写入平台二进制
	npm --prefix web run build
	ldflags=; \
	if [ -e .git ] && command -v git >/dev/null; then \
		version=$(GIT_VERSION_SHELL_EXPR) || exit 1; \
		ldflags="-X main.version=$$version"; \
	fi; \
	go build -ldflags "$$ldflags" -o $(PLATFORM_BIN) ./cmd/platform

run: build ## 在同一端口提供页面和 API
	$(PLATFORM_BIN) --web-dir $(WEB_DIST)

image: ## 构建带 Git 版本的 Docker 镜像
	version=$(GIT_VERSION_SHELL_EXPR) && \
	docker build --build-arg VERSION="$$version" -t $(IMAGE) .

gen: ## 根据 OpenAPI 契约生成前端类型
	npm --prefix web run gen

fmt: ## 格式化 Go 和前端代码
	gofmt -w $(GO_FMT_DIRS)
	npm --prefix web run fmt

lint: ## 检查前后端代码、格式和类型
	@files=$$(gofmt -l $(GO_FMT_DIRS)) || exit 1; \
	if [ -n "$$files" ]; then echo "请用 gofmt 格式化以下文件"; echo "$$files"; exit 1; fi
	go vet ./...
	go tool staticcheck ./...
	npm --prefix web run lint

test: ## 运行 Go 竞态测试、前端测试和脚本测试
	go test -race ./...
	npm --prefix web test
	node --test scripts/task-reliability.test.mjs scripts/kind/design-deadline.test.mjs scripts/kind/check-design.test.mjs \
		scripts/kind/dispatch-cleanup.test.mjs scripts/kind/platform-run.test.mjs
	./scripts/test-e2e-interrupt.sh

check: lint test ## 运行静态检查、Go 和前端测试，核对生成的前端类型
	$(MAKE) gen
	git diff --exit-code -- web/src/api/schema.d.ts

bench-sched: ## 向标准输出打印离线调度基准的 Markdown 报告
	@go run ./cmd/bench-sched

smoke: build ## 在临时端口验证页面、API 和优雅退出
	./scripts/smoke.sh $(PLATFORM_BIN) $(WEB_DIST)

smoke-image: ## 验证已构建镜像的版本、首页、正常退出和卷持久化
	@version=$(GIT_VERSION_SHELL_EXPR) || exit 1; \
	exec ./scripts/smoke-image.sh "$(IMAGE)" "$$version" "$(WEB_DIST)/index.html"

e2e: ## 用 Chromium 验证任务提交、排队和重新放行
	@test -x $(PLATFORM_BIN) && test -f $(WEB_DIST)/index.html || $(MAKE) build
	./scripts/e2e.sh $(PLATFORM_BIN) $(WEB_DIST)

demo: ## 用独立空库演示六个必测场景和资源碎片
	@node scripts/demo.mjs

db-reset: ## 删除本地默认数据库和 WAL 相关文件（先停止平台）
	rm -f .local/data/platform.db .local/data/platform.db-wal .local/data/platform.db-shm

clean: ## 清理平台二进制和前端构建产物
	rm -rf .local/bin/ web/dist/
