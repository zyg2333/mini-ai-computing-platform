.PHONY: help deps dev-api dev-web gen fmt lint test check db-reset

# 避免 ./... 扫描 web/node_modules 中的 Go 示例代码。
GO_DIRS := ./cmd ./internal
GO_PACKAGES := $(addsuffix /...,$(GO_DIRS))

help: ## 列出可用命令
	@awk 'BEGIN {FS = ":.*## "} /^[a-zA-Z0-9_-]+:.*## / {printf "  make %-12s %s\n", $$1, $$2}' $(MAKEFILE_LIST)

deps: ## 按锁文件安装前端依赖
	npm --prefix web ci

dev-api: ## 启动后端 API
	go build -o .local/bin/platform ./cmd/platform
	.local/bin/platform

dev-web: ## 启动 Vite 开发服务器
	npm --prefix web run dev

gen: ## 根据 OpenAPI 契约生成前端类型
	npm --prefix web run gen

fmt: ## 格式化 Go 和前端代码
	gofmt -w $(GO_DIRS)
	npm --prefix web run fmt

lint: ## 检查前后端代码、格式和类型
	@files=$$(gofmt -l $(GO_DIRS)) || exit 1; \
	if [ -n "$$files" ]; then echo "请用 gofmt 格式化以下文件"; echo "$$files"; exit 1; fi
	go vet $(GO_PACKAGES)
	go tool staticcheck $(GO_PACKAGES)
	npm --prefix web run lint

test: ## 运行 Go 竞态测试和前端测试
	go test -race $(GO_PACKAGES)
	npm --prefix web test

check: lint test ## 运行全部检查和测试，核对生成的前端类型
	$(MAKE) gen
	git diff --exit-code -- web/src/api/schema.d.ts

db-reset: ## 删除本地默认数据库和 WAL 相关文件（先停止平台）
	rm -f .local/data/platform.db .local/data/platform.db-wal .local/data/platform.db-shm
