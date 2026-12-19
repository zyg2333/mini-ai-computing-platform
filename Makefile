.PHONY: help deps dev-api dev-web build run gen fmt lint test check smoke e2e db-reset clean

GO_FMT_DIRS := ./cmd ./internal
PLATFORM_BIN := .local/bin/platform
WEB_DIST := web/dist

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
		version=$$(git describe --tags --always --dirty) || exit 1; \
		ldflags="-X main.version=$$version"; \
	fi; \
	go build -ldflags "$$ldflags" -o $(PLATFORM_BIN) ./cmd/platform

run: build ## 在同一端口提供页面和 API
	$(PLATFORM_BIN) --web-dir $(WEB_DIST)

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

test: ## 运行 Go 竞态测试和前端测试
	go test -race ./...
	npm --prefix web test

check: lint test ## 运行静态检查、Go 和前端测试，核对生成的前端类型
	$(MAKE) gen
	git diff --exit-code -- web/src/api/schema.d.ts

smoke: build ## 在临时端口验证页面、API 和优雅退出
	./scripts/smoke.sh $(PLATFORM_BIN) $(WEB_DIST)

# 将 Playwright 放到独立进程组，中断时转发 SIGINT，让它先关闭平台和测试进程，再清理目录。
e2e: SHELL := /bin/bash
e2e: ## 用 Chromium 验证任务提交、排队和重新放行
	@test -x $(PLATFORM_BIN) && test -f $(WEB_DIST)/index.html || $(MAKE) build
	@tmp=$$(mktemp -d) || exit 1; \
	trap 'rm -rf "$$tmp"' EXIT; \
	set -m; \
	PLATFORM_BIN=$(PLATFORM_BIN) WEB_DIST=$(WEB_DIST) E2E_DB="$$tmp/platform.db" \
		web/node_modules/.bin/playwright test --config web/e2e --output "$$tmp/results" & \
	runner=$$!; \
	trap 'kill -INT "$$runner" 2>/dev/null; wait "$$runner"; exit 1' INT TERM; \
	wait "$$runner"

db-reset: ## 删除本地默认数据库和 WAL 相关文件（先停止平台）
	rm -f .local/data/platform.db .local/data/platform.db-wal .local/data/platform.db-shm

clean: ## 清理平台二进制和前端构建产物
	rm -rf .local/bin/ web/dist/
