.DEFAULT_GOAL := help

PROJECT ?= cyberfield
ENV_FILE ?= .env
SERVICE ?=
APP_SERVICES := cyberfieldd cyberfield-gateway web
TARGET_SERVICES = $(if $(strip $(SERVICE)),$(SERVICE),$(APP_SERVICES))
COMPOSE = docker compose --project-name "$(PROJECT)" --env-file "$(ENV_FILE)" -f deploy/compose.yaml
TEST_DATABASE_PORT ?= 0
TAIL ?= 100
WEB_URL ?= http://127.0.0.1:39888
BACKUP_DIR ?= .cyberfield/backups
ACTION ?= up
S ?= L1-struts2
F ?= campaigns/campaign.example.yaml
DIR ?=
ALL ?=
DRY_RUN ?=
API_URL ?= $(if $(CYBERFIELD_API_URL),$(CYBERFIELD_API_URL),http://127.0.0.1:39880)

.PHONY: help build build-api build-web test test-unit test-integration test-db test-module test-browser check fmt \
	config-check up deploy down status logs restart health backup-db scenario campaign reset clean scenario-import scenario-templates

help: ## 显示命令；SERVICE 可指定一个或多个 Compose 服务
	@awk 'BEGIN {FS = ":.*## "; print "CyberField — make <command> [SERVICE=web]\n"} /^[a-zA-Z_-]+:.*## / {printf "  %-16s %s\n", $$1, $$2}' $(MAKEFILE_LIST)

build: build-api build-web ## 本地构建前后端（首次需 cd web && npm ci）
build-api:
	go build ./...
build-web:
	npm --prefix web run build

check: ## Go 静态检查和前端类型检查
	go vet ./...
	npm --prefix web run check

test: test-unit test-db test-module ## Go、独立 PostgreSQL 集成和 Python 测试
test-unit:
	go test ./...
test-integration: ## 对显式指定的一次性 PostgreSQL 运行 repository 集成测试
	@test -n "$(CYBERFIELD_TEST_DATABASE_URL)" || { echo 'CYBERFIELD_TEST_DATABASE_URL 未设置；拒绝连接未知数据库' >&2; exit 2; }
	CYBERFIELD_TEST_DATABASE_URL="$(CYBERFIELD_TEST_DATABASE_URL)" go test ./internal/adapter/postgres -count=1
test-db: ## 启动 tmpfs PostgreSQL、运行集成测试并自动删除容器
	@set -eu; \
	test_project="$(PROJECT)-test-$$$$"; \
	compose() { docker compose --project-name "$$test_project" -f deploy/test-postgres.compose.yaml "$$@"; }; \
	cleanup() { compose down --volumes --remove-orphans >/dev/null 2>&1 || true; }; \
	trap cleanup EXIT INT TERM; \
	CYBERFIELD_TEST_DATABASE_PORT="$(TEST_DATABASE_PORT)" compose up -d --wait; \
	test_port=$$(compose port postgres-test 5432 | sed 's/.*://'); \
	$(MAKE) test-integration CYBERFIELD_TEST_DATABASE_URL="postgres://cyberfield:cyberfield@127.0.0.1:$$test_port/cyberfield_test?sslmode=disable"
test-module:
	python3 -m pytest tests/python -q
test-browser: ## 构建前端并运行浏览器测试
	npm --prefix web run test:browser

fmt: ## 格式化 Go 源码
	gofmt -w cmd internal tests

config-check: ## 校验 Compose 配置，不输出密钥
	$(COMPOSE) config --quiet

up: config-check ## 首次启动全栈；SERVICE 可缩小范围（包含依赖）
	$(COMPOSE) up -d --build $(SERVICE)

deploy: config-check ## 重建并更新前后端、认证网关；不重启依赖
	$(COMPOSE) build $(TARGET_SERVICES)
	$(COMPOSE) up -d --no-deps --wait --wait-timeout 120 $(TARGET_SERVICES)
	$(if $(filter cyberfieldd,$(TARGET_SERVICES)),$(COMPOSE) restart --no-deps web)
	$(MAKE) health

down: ## 停止全栈并保留数据卷；SERVICE 指定时只停止服务
	$(COMPOSE) $(if $(strip $(SERVICE)),stop $(SERVICE),down)

status: ## 查看容器状态（含已停止服务）
	$(COMPOSE) ps -a $(SERVICE)

logs: ## 跟踪应用日志；可指定 SERVICE 和 TAIL=100
	$(COMPOSE) logs --follow --tail $(TAIL) $(TARGET_SERVICES)

restart: ## 重启应用进程，不构建；配置或代码更新请用 deploy
	$(COMPOSE) restart --no-deps $(TARGET_SERVICES)

health: ## 检查网页入口及其 OAuth 后端；自定义端口用 WEB_URL
	curl --fail --silent --show-error --retry 20 --retry-all-errors --retry-delay 1 --max-time 5 "$(WEB_URL)/health"
	curl --fail --silent --show-error --retry 20 --retry-all-errors --retry-delay 1 --max-time 5 "$(WEB_URL)/auth/session"

backup-db: ## 备份平台 PostgreSQL 到 BACKUP_DIR（不含外部服务和环境资源）
	@set -eu; umask 077; mkdir -p "$(BACKUP_DIR)"; \
	backup_file=$$(mktemp "$(BACKUP_DIR)/postgres-$$(date +%Y%m%d-%H%M%S)-XXXXXX.dump"); \
	if $(COMPOSE) exec -T postgres pg_dump -U cyberfield -d cyberfield -Fc > "$$backup_file"; then \
		printf '数据库备份：%s\n' "$$backup_file"; \
	else rm -f "$$backup_file"; exit 1; fi

scenario-templates: ## 列出内置赛题模板
	./cyberfield scenario templates

scenario-import: ## 仅导入赛题：S=模板名 / DIR=文件夹 / ALL=1；DRY_RUN=1 预览
	./cyberfield scenario import $(if $(strip $(DIR)),--dir "$(DIR)",$(if $(filter 1,$(ALL)),--all,--template "$(S)")) --api-url "$(API_URL)" $(if $(filter 1,$(DRY_RUN)),--dry-run)

scenario: ## 赛题脚本：ACTION=up|down|status|clean S=目录名
	./cyberfield scenario $(ACTION) -s "$(S)"
campaign: ## 比赛脚本：ACTION=up|down|status|clean F=配置路径
	./cyberfield campaign $(ACTION) -f "$(F)"

reset: ## 危险：直接清空测试平台数据与环境（无确认）
	./cyberfield reset

# 旧 clean 会删除全部数据卷；不再提供这个易误用入口。
clean:
	@echo 'clean 已移除：停服务用 make down；从零清理用 make reset。'
	@exit 1
