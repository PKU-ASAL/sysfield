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
BUNDLE ?=
IMAGES ?= all
OFFLINE_OUT ?= dist
OFFLINE_DEST ?= .cyberfield/offline
OFFLINE_VERSION ?=
PYTHON ?= uv run --with pytest --with pyyaml python

.PHONY: help build build-api build-web test test-unit test-integration test-db test-module test-browser test-contract check fmt \
	config-check up deploy down status logs restart health backup-db scenario campaign reset clean scenario-import scenario-templates \
	e2e-allinone e2e-live e2e-dsh e2e-clean offline-pack offline-up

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

SUITE ?=
ifeq ($(SUITE),)
TEST_TARGETS := test-unit test-db test-module
else ifeq ($(SUITE),unit)
TEST_TARGETS := test-unit
else ifeq ($(SUITE),db)
TEST_TARGETS := test-db
else ifeq ($(SUITE),module)
TEST_TARGETS := test-module
else ifeq ($(SUITE),contract)
TEST_TARGETS := test-contract
else ifeq ($(SUITE),browser)
TEST_TARGETS := test-browser
else ifeq ($(SUITE),e2e-allinone)
TEST_TARGETS := e2e-allinone
else ifeq ($(SUITE),e2e-live)
TEST_TARGETS := e2e-live
else ifeq ($(SUITE),e2e-dsh)
TEST_TARGETS := e2e-dsh
else ifeq ($(SUITE),all)
TEST_TARGETS := test-unit test-db test-module test-browser e2e-allinone
else
$(error Unknown SUITE='$(SUITE)'; choose unit, db, module, contract, browser, e2e-allinone, e2e-live, e2e-dsh, or all)
endif

test: $(TEST_TARGETS) ## 按 SUITE 选择测试；未指定时运行本地默认测试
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
	$(PYTHON) -m pytest tests/python -q
test-contract:
	go test ./tests/contract/... -count=1
test-browser: ## 构建前端并运行浏览器测试
	npm --prefix web run test:browser

e2e-allinone: ## 隔离完整栈全流程 E2E（需 Docker + Sysbox + WireGuard，无模型密钥）
	$(PYTHON) -m pytest tests/e2e/test_allinone.py -v

e2e-live: ## 指定平台全流程 E2E（需 E2E_BASE_URL 和 E2E_TOKEN_FILE）
	$(PYTHON) -m pytest tests/e2e/test_live.py -v

e2e-dsh: ## headless dsh 全流程 E2E（需 DEEPSEEK_API_KEY/LLM_API_KEY 模型网关）
	$(PYTHON) -m pytest tests/e2e/test_dsh.py -v

e2e-clean: ## 清理跑挂后残留的 E2E Compose 栈与 Sysbox 靶机/网络
	@for project in $$(docker compose ls -q 2>/dev/null || true); do \
		case "$$project" in \
			cyberfield-e2e-*) \
				docker compose -p "$$project" -f tests/e2e/compose.yaml down --volumes --remove-orphans >/dev/null 2>&1 || true ;; \
		esac; \
	done
	@docker rm -f $$(docker ps -aq --filter "name=sysbox-lab-cf-" 2>/dev/null) >/dev/null 2>&1 || true
	@docker network rm $$(docker network ls -q --filter "name=sysbox-nat-lab-cf-" 2>/dev/null) >/dev/null 2>&1 || true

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

offline-pack: ## 构建 Linux amd64 平台+官方赛题离线包；OFFLINE_OUT=dist
	python3 scripts/offline_bundle.py pack --env-file "$(ENV_FILE)" --output "$(OFFLINE_OUT)" --project "$(PROJECT)" $(if $(strip $(OFFLINE_VERSION)),--version "$(OFFLINE_VERSION)")

offline-up: ## 校验并导入离线包；BUNDLE=... IMAGES=platform|scenarios|all
	@test -n "$(BUNDLE)" || { echo '必须指定 BUNDLE=/path/to/cyberfield-offline-*.tar.gz' >&2; exit 2; }
	python3 scripts/offline_bundle.py up --bundle "$(BUNDLE)" --images "$(IMAGES)" --env-file "$(ENV_FILE)" --destination "$(OFFLINE_DEST)"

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
