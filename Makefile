.PHONY: help dev-api lint test check db-reset

help: ## 列出可用命令
	@awk 'BEGIN {FS = ":.*## "} /^[a-zA-Z0-9_-]+:.*## / {printf "  make %-12s %s\n", $$1, $$2}' $(MAKEFILE_LIST)

dev-api: ## 启动后端 API
	go build -o .local/bin/platform ./cmd/platform
	.local/bin/platform

lint: ## 检查 Go 格式并运行 vet 和 staticcheck
	@files=$$(gofmt -l cmd internal) || exit 1; \
	if [ -n "$$files" ]; then echo "请用 gofmt 格式化以下文件"; echo "$$files"; exit 1; fi
	go vet ./...
	go tool staticcheck ./...

test: ## 运行 Go 测试并检测数据竞争
	go test -race ./...

check: lint test ## 运行全部代码检查和测试

db-reset: ## 删除本地默认数据库和 WAL 相关文件（先停止平台）
	rm -f .local/data/platform.db .local/data/platform.db-wal .local/data/platform.db-shm
