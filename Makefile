.DEFAULT_GOAL := help

PNPM ?= pnpm
ENV_FILE ?= .env
# Read only validated selector fields; never source secrets as Make or shell code.
shell_quote = '$(subst ','"'"',$(1))'
instance_setting = $(if $(filter __INSTANCE_ERROR__,$(shell python3 scripts/instance_setting.py --env-file $(call shell_quote,$(ENV_FILE)) $(1) || echo __INSTANCE_ERROR__)),$(error Cannot resolve instance settings from $(ENV_FILE)),$(shell python3 scripts/instance_setting.py --env-file $(call shell_quote,$(ENV_FILE)) $(1)))
PROJECT ?= $(call instance_setting,project)
SERVICE ?=
APP_SERVICES := api gateway web
TARGET_SERVICES = $(if $(strip $(SERVICE)),$(SERVICE),$(APP_SERVICES))
# 分层：与 deploy/compose.yaml 的 x-sysfield-tiers 必须一致
# （tests/python/test_stack_parity.py 断言二者不漂移）。无 profile 的服务永远启动。
PROFILES ?= $(call instance_setting,profiles)
LIVE_CONFIG ?= tests/e2e/env/.env.live
VM_CONFIG ?= deploy/vm/.env.vm
# COMPOSE_PROJECT_NAME 与 --project-name 必须是同一个值：观测链路的取流脚本
# (deploy/scripts/tetragon-stream.sh) 按 label 里的项目名过滤容器。
# --profile 是全局 flag，必须位于子命令之前。
COMPOSE = python3 scripts/compose.py --project "$(PROJECT)" --env-file "$(ENV_FILE)" --profiles $(PROFILES) --
TEST_DATABASE_PORT ?= 0
# Disposable tests must not depend on a deployed instance or its .env.
TEST_PROJECT_PREFIX ?= sysfield-test
E2E_RESOURCE_WORKERS ?= 4
TAIL ?= 100
WEB_URL ?= $(call instance_setting,web_url)
BACKUP_DIR ?= $(call instance_setting,backup_root)
ACTION ?= up
S ?= L1-struts2
F ?= campaigns/campaign.example.yaml
DIR ?=
ALL ?=
DRY_RUN ?=
API_URL ?= $(if $(SYSFIELD_API_URL),$(SYSFIELD_API_URL),http://127.0.0.1:39880)
BUNDLE ?=
IMAGES ?= all
PYTHON ?= uv run --with pytest --with pyyaml python

.PHONY: help build build-api build-web test test-unit test-integration test-db test-module test-browser test-contract check fmt \
	config-check up deploy down status logs restart health backup-db scenario campaign reset clean scenario-import scenario-templates \
	e2e-flow e2e-closed-loop e2e-access e2e-boundaries e2e-observability e2e-recovery e2e-adversarial e2e-offensive-full e2e-office-intranet e2e-office-intranet-multi e2e-office-intranet-reset e2e-resource-execution e2e-scenario-release e2e-capacity e2e-live-preflight e2e-live e2e-dsh e2e-vm-preflight e2e-vm e2e-clean

help: ## 显示命令；SERVICE 可指定一个或多个 Compose 服务
	@awk 'BEGIN {FS = ":.*## "; print "sysfield-match — make <command> [SERVICE=web]\n"} /^[a-zA-Z_-]+:.*## / {printf "  %-16s %s\n", $$1, $$2}' $(MAKEFILE_LIST)

build: build-api build-web ## 本地构建前后端（首次需 pnpm install --frozen-lockfile）
build-api:
	cd services/match && go build ./...
build-web:
	$(PNPM) -r --if-present build

check: ## Go、前端与文档链接检查
	cd services/match && go vet ./...
	$(PNPM) -r --if-present lint
	$(PNPM) --filter @sysfield/match format:check
	$(PNPM) -r --if-present check
	node scripts/check_docs_links.mjs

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
else ifeq ($(SUITE),e2e-flow)
TEST_TARGETS := e2e-flow
else ifeq ($(SUITE),e2e-closed-loop)
TEST_TARGETS := e2e-closed-loop
else ifeq ($(SUITE),e2e-access)
TEST_TARGETS := e2e-access
else ifeq ($(SUITE),e2e-boundaries)
TEST_TARGETS := e2e-boundaries
else ifeq ($(SUITE),e2e-observability)
TEST_TARGETS := e2e-observability
else ifeq ($(SUITE),e2e-recovery)
TEST_TARGETS := e2e-recovery
else ifeq ($(SUITE),e2e-live)
TEST_TARGETS := e2e-live
else ifeq ($(SUITE),e2e-dsh)
TEST_TARGETS := e2e-dsh
else ifeq ($(SUITE),e2e-scenario-release)
TEST_TARGETS := e2e-scenario-release
else ifeq ($(SUITE),e2e-capacity)
TEST_TARGETS := e2e-capacity
else ifeq ($(SUITE),e2e-adversarial)
TEST_TARGETS := e2e-adversarial
else ifeq ($(SUITE),e2e-offensive-full)
TEST_TARGETS := e2e-offensive-full
else ifeq ($(SUITE),e2e-office-intranet)
TEST_TARGETS := e2e-office-intranet
else ifeq ($(SUITE),e2e-office-intranet-multi)
TEST_TARGETS := e2e-office-intranet-multi
else ifeq ($(SUITE),e2e-office-intranet-reset)
TEST_TARGETS := e2e-office-intranet-reset
else ifeq ($(SUITE),e2e-resource-execution)
TEST_TARGETS := e2e-resource-execution
else ifeq ($(SUITE),e2e-admin-environment-control)
TEST_TARGETS := e2e-admin-environment-control
else ifeq ($(SUITE),e2e-observation-export)
TEST_TARGETS := e2e-observation-export
else ifeq ($(SUITE),e2e-vm)
TEST_TARGETS := e2e-vm
else ifeq ($(SUITE),all)
TEST_TARGETS := test-unit test-db test-module test-browser e2e-flow e2e-access e2e-observability e2e-recovery
else
$(error Unknown SUITE='$(SUITE)'; choose unit, db, module, contract, browser, e2e-flow, e2e-closed-loop, e2e-access, e2e-boundaries, e2e-observability, e2e-recovery, e2e-adversarial, e2e-offensive-full, e2e-office-intranet, e2e-office-intranet-multi, e2e-office-intranet-reset, e2e-admin-environment-control, e2e-observation-export, e2e-live, e2e-dsh, e2e-vm, e2e-resource-execution, e2e-scenario-release, e2e-capacity, or all)
endif

# A host has only one WireGuard data plane; aggregate suites must be serial.
.NOTPARALLEL: test

test: $(TEST_TARGETS) ## 按 SUITE 选择测试；未指定时运行本地默认测试
test-unit:
	cd services/match && go test ./...
test-integration: ## 对显式指定的一次性 PostgreSQL 运行 repository 集成测试
	@test -n "$(SYSFIELD_TEST_DATABASE_URL)" || { echo 'SYSFIELD_TEST_DATABASE_URL 未设置；拒绝连接未知数据库' >&2; exit 2; }
	cd services/match && SYSFIELD_TEST_DATABASE_URL="$(SYSFIELD_TEST_DATABASE_URL)" go test ./internal/adapter/postgres -count=1
test-db: ## 启动 tmpfs PostgreSQL、运行集成测试并自动删除容器
	@set -eu; \
	test_project="$(TEST_PROJECT_PREFIX)-$$$$"; \
	compose() { SYSFIELD_DATA_DIR="/tmp/$$test_project-state" SYSFIELD_MASTER_KEY="test-only-master-key-0123456789abcdef" SYSFIELD_WG_CONTROL_TOKEN="test-only-control-token-0123456789" COMPOSE_PROFILES=test COMPOSE_PROJECT_NAME="$$test_project" docker compose --project-name "$$test_project" \
		--env-file tests/e2e/env/e2e.env --profile test -f deploy/compose.yaml "$$@"; }; \
	cleanup() { compose down --volumes --remove-orphans >/dev/null 2>&1 || true; }; \
	trap cleanup EXIT INT TERM; \
	SYSFIELD_MASTER_KEY=$${SYSFIELD_MASTER_KEY:-test-only-master-key-0123456789abcdef} \
	SYSFIELD_WG_CONTROL_TOKEN=$${SYSFIELD_WG_CONTROL_TOKEN:-test-only-control-token-0123456789} \
	SYSFIELD_DATA_DIR="/tmp/$$test_project-state" SYSFIELD_TEST_DATABASE_PORT="$(TEST_DATABASE_PORT)" compose up -d --wait postgres-test; \
	test_port=$$(compose port postgres-test 5432 | sed 's/.*://'); \
	$(MAKE) test-integration SYSFIELD_TEST_DATABASE_URL="postgres://sysfield:sysfield@127.0.0.1:$$test_port/sysfield_test?sslmode=disable"
test-module:
	$(PYTHON) -m pytest tests/python tests/e2e/unit -q
test-contract:
	cd services/match && go test ./tests/contract/... -count=1
test-browser: ## 构建前端并运行浏览器测试
	$(PNPM) --filter @sysfield/match test:browser

e2e-flow: ## 核心主链路 E2E：管理员建赛→选手接入解题→计分→归档（需 Docker + Sysbox + WireGuard）
	$(PYTHON) -m pytest tests/e2e/test_flow.py -v

e2e-closed-loop: ## 单套件闭环 E2E：CLI 导入→三题切换→解题→蓝队观测/导出→归档清理（需 Sysbox/Tetragon）
	@test -n "$(SYSBOX_IMAGE)" || { echo 'Set SYSBOX_IMAGE to a verified durable runtime API/agent image' >&2; exit 2; }
	SYSBOX_IMAGE="$(SYSBOX_IMAGE)" E2E_RECONCILE_WORKERS="$(E2E_RESOURCE_WORKERS)" $(PYTHON) -m pytest tests/e2e/test_closed_loop.py -v

e2e-scenario-release: ## 前置 AND 解锁、统一关闭/开放和真实接入撤销（仅隔离宿主）
	@test -n "$(SYSBOX_IMAGE)" || { echo 'Set SYSBOX_IMAGE to a verified durable runtime image' >&2; exit 2; }
	SYSBOX_IMAGE="$(SYSBOX_IMAGE)" E2E_RECONCILE_WORKERS="$(E2E_RESOURCE_WORKERS)" $(PYTHON) -m pytest tests/e2e/test_scenario_release.py -v

e2e-boundaries: ## 可见性/窗口/失败所有权边界 E2E：entry-only、admin-only、未开赛、Apply 失败保留所有权
	@test -n "$(SYSBOX_IMAGE)" || { echo 'Set SYSBOX_IMAGE to a verified durable runtime API/agent image' >&2; exit 2; }
	SYSBOX_IMAGE="$(SYSBOX_IMAGE)" E2E_RECONCILE_WORKERS="$(E2E_RESOURCE_WORKERS)" $(PYTHON) -m pytest tests/e2e/test_boundaries.py -v

e2e-access: ## 接入隔离与恢复 E2E：数据面重启恢复、跨队隔离、放宽配置仍隔离
	$(PYTHON) -m pytest tests/e2e/test_access.py -v

e2e-observability: ## 真实 Tetragon、文件、Loki、网关与进程指标 E2E
	$(PYTHON) -m pytest tests/e2e/test_observability.py -v

e2e-recovery: ## 隔离状态恢复与观测证据恢复 E2E
	$(PYTHON) -m pytest tests/e2e/test_recovery.py -v

e2e-live-preflight: ## 检查 live E2E 配置、token 文件和目标健康状态
	$(PYTHON) scripts/e2e_acceptance.py live-preflight --env-file "$(if $(strip $(CONFIG)),$(CONFIG),$(LIVE_CONFIG))"

e2e-live: e2e-live-preflight ## 一键指定平台 E2E（只使用预先创建的 E2E_TOKEN_FILE）
	./scripts/test-e2e-live.sh --env-file "$(if $(strip $(CONFIG)),$(CONFIG),$(LIVE_CONFIG))"

e2e-dsh: ## 一键 headless dsh E2E（自动构建镜像，需模型网关密钥）
	./scripts/test-e2e-dsh.sh $(if $(strip $(CONFIG)),--env-file "$(CONFIG)",)

e2e-vm-preflight: ## 检查 Firecracker VM E2E 的显式运行前置条件
	./scripts/test-e2e-vm.sh --env-file "$(VM_CONFIG)" --preflight

e2e-vm: e2e-vm-preflight ## 运行 Firecracker VM 专项 E2E（必须显式启用）
	./scripts/test-e2e-vm.sh --env-file "$(VM_CONFIG)" $(ARGS)

e2e-clean: ## 只清理明确归属 E2E Compose 项目的资源；保留未标记的 Sysbox 残留
	$(PYTHON) scripts/e2e_cleanup.py

fmt: ## 格式化 Go 和前端源码
	gofmt -w services/match/cmd services/match/internal services/match/tests tests
	npm --prefix apps/match run format

config-check: ## 校验 Compose 配置，不输出密钥
	$(COMPOSE) config --quiet

up: config-check ## 首次启动全栈；SERVICE 可缩小范围（包含依赖）
	$(COMPOSE) up -d --build $(SERVICE)

deploy: config-check ## 重建并更新前后端、认证网关；不重启依赖
	$(COMPOSE) build $(TARGET_SERVICES)
	$(COMPOSE) up -d --no-deps --wait --wait-timeout 120 $(TARGET_SERVICES)
	$(if $(filter api,$(TARGET_SERVICES)),$(COMPOSE) restart --no-deps web)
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
	curl --fail --silent --show-error --max-time 5 "$(WEB_URL)/ready"

backup-db: ## 备份平台 PostgreSQL 到 BACKUP_DIR（不含外部服务和环境资源）
	@set -eu; umask 077; mkdir -p "$(BACKUP_DIR)"; \
	backup_file=$$(mktemp "$(BACKUP_DIR)/postgres-$$(date +%Y%m%d-%H%M%S)-XXXXXX.dump"); \
	if $(COMPOSE) exec -T postgres sh -c 'exec pg_dump -U "$$POSTGRES_USER" -d "$$POSTGRES_DB" -Fc' > "$$backup_file"; then \
		printf '数据库备份：%s\n' "$$backup_file"; \
	else rm -f "$$backup_file"; exit 1; fi

scenario-templates: ## 列出内置赛题模板
	./sysfield scenario templates

scenario-import: ## 仅导入赛题：S=模板名 / DIR=文件夹 / ALL=1；DRY_RUN=1 预览
	./sysfield scenario import $(if $(strip $(DIR)),--dir "$(DIR)",$(if $(filter 1,$(ALL)),--all,--template "$(S)")) --api-url "$(API_URL)" $(if $(filter 1,$(DRY_RUN)),--dry-run)

scenario: ## 赛题脚本：ACTION=up|down|status|clean S=目录名
	./sysfield scenario $(ACTION) -s "$(S)" --project "$(PROJECT)" --env-file "$(ENV_FILE)"
campaign: ## 比赛脚本：ACTION=up|down|status|clean F=配置路径
	./sysfield campaign $(ACTION) -f "$(F)" --project "$(PROJECT)" --env-file "$(ENV_FILE)"

reset: ## 归档本实例全部比赛并等待资源释放（保留成绩和记录）
	./sysfield reset --project "$(PROJECT)" --env-file "$(ENV_FILE)"

# 旧 clean 会删除全部数据卷；不再提供这个易误用入口。
clean:
	@echo 'clean 已移除：停服务用 make down；从零清理用 make reset。'
	@exit 1

.PHONY: e2e-adversarial e2e-offensive-full e2e-resource-execution e2e-admin-environment-control e2e-observation-export
e2e-adversarial: ## 真实红蓝共享 Match Docker/Sysbox/WireGuard 验收，须显式 SYSBOX_IMAGE
	@test -n "$(SYSBOX_IMAGE)" || { echo 'Set SYSBOX_IMAGE to a verified durable runtime API/agent image' >&2; exit 2; }
	SYSBOX_IMAGE="$(SYSBOX_IMAGE)" E2E_RECONCILE_WORKERS="$(E2E_RESOURCE_WORKERS)" $(PYTHON) -m pytest tests/e2e/test_adversarial_shared.py -v

e2e-offensive-full: ## 仿真 offensive 比赛全流程：攻击、记分、自助重置、蓝队遥测与清理
	@test -n "$(SYSBOX_IMAGE)" || { echo 'Set SYSBOX_IMAGE to a verified durable runtime API/agent image' >&2; exit 2; }
	SYSBOX_IMAGE="$(SYSBOX_IMAGE)" E2E_RECONCILE_WORKERS="$(E2E_RESOURCE_WORKERS)" $(PYTHON) -m pytest tests/e2e/test_offensive_full.py -v

e2e-office-intranet: ## L3 办公内网赛题验收：全链 walkthrough、六 flag 记分、蜜罐假 flag 拒绝
	@test -n "$(SYSBOX_IMAGE)" || { echo 'Set SYSBOX_IMAGE to a verified durable runtime API/agent image' >&2; exit 2; }
	SYSBOX_IMAGE="$(SYSBOX_IMAGE)" $(PYTHON) -m pytest tests/e2e/test_office_intranet.py -v

e2e-office-intranet-multi: ## L3 办公内网三队并发验收：同时建环境、独立 /24、互不串扰、各自判分
	@test -n "$(SYSBOX_IMAGE)" || { echo 'Set SYSBOX_IMAGE to a verified durable runtime API/agent image' >&2; exit 2; }
	SYSBOX_IMAGE="$(SYSBOX_IMAGE)" E2E_RECONCILE_WORKERS="$(E2E_RESOURCE_WORKERS)" $(PYTHON) -m pytest tests/e2e/test_office_intranet_multi.py -v

e2e-office-intranet-reset: ## L3 办公内网 reset 换代验收：gen0 解题 → 自助 reset → gen1 重建、旧 flag 判错、不重复计分
	@test -n "$(SYSBOX_IMAGE)" || { echo 'Set SYSBOX_IMAGE to a verified durable runtime API/agent image' >&2; exit 2; }
	SYSBOX_IMAGE="$(SYSBOX_IMAGE)" E2E_RECONCILE_WORKERS="$(E2E_RESOURCE_WORKERS)" $(PYTHON) -m pytest tests/e2e/test_office_intranet_reset.py -v

release-rehearsal: ## 使用显式旧/新镜像和隔离命令执行发布、备份、升级、回退演练
	@test -n "$(RELEASE_OLD_IMAGE)" -a -n "$(RELEASE_NEW_IMAGE)" -a -n "$(RELEASE_PROJECT)" -a -n "$(RELEASE_ENV_FILE)" -a -n "$(RELEASE_BACKUP)" || { echo 'Set RELEASE_OLD_IMAGE, RELEASE_NEW_IMAGE, RELEASE_PROJECT, RELEASE_ENV_FILE and RELEASE_BACKUP' >&2; exit 2; }
	$(PYTHON) scripts/release_rehearsal.py --old-image "$(RELEASE_OLD_IMAGE)" --new-image "$(RELEASE_NEW_IMAGE)" --project "$(RELEASE_PROJECT)" --env-file "$(RELEASE_ENV_FILE)" --backup "$(RELEASE_BACKUP)" --old-command "$(RELEASE_OLD_COMMAND)" --new-command "$(RELEASE_NEW_COMMAND)" --rollback-command "$(RELEASE_ROLLBACK_COMMAND)"

e2e-resource-execution: ## 现代资源执行隔离与 API 重启验收，须显式 SYSBOX_IMAGE
	@test -n "$(SYSBOX_IMAGE)" || { echo 'Set SYSBOX_IMAGE to a verified durable runtime API/agent image' >&2; exit 2; }
	SYSBOX_IMAGE="$(SYSBOX_IMAGE)" E2E_RECONCILE_WORKERS="$(E2E_RESOURCE_WORKERS)" $(PYTHON) -m pytest tests/e2e/test_resource_execution.py -v

e2e-admin-environment-control: ## 管理员暂停/恢复/归档真实环境，含撤销接入与保留成绩
	@test -n "$(SYSBOX_IMAGE)" || { echo 'Set SYSBOX_IMAGE to a verified durable runtime API/agent image' >&2; exit 2; }
	SYSBOX_IMAGE="$(SYSBOX_IMAGE)" $(PYTHON) -m pytest tests/e2e/test_admin_environment_control.py -v

e2e-observation-export: ## Loki 不可用时经鉴权代理读取并导出归档
	@test -n "$(SYSBOX_IMAGE)" || { echo 'Set SYSBOX_IMAGE to a verified durable runtime API/agent image' >&2; exit 2; }
	SYSBOX_IMAGE="$(SYSBOX_IMAGE)" E2E_OBSERVATION_SOURCE_IMAGE="$(E2E_OBSERVATION_SOURCE_IMAGE)" $(PYTHON) -m pytest tests/e2e/test_observation_export.py -v

e2e-capacity: ## 同一真实队伍负载的 1/2/4 worker 采样，须显式 SYSBOX_IMAGE
	@test -n "$(SYSBOX_IMAGE)" || { echo 'Set SYSBOX_IMAGE to the verified runtime image' >&2; exit 2; }
	SYSBOX_IMAGE="$(SYSBOX_IMAGE)" E2E_CAPACITY=1 $(PYTHON) -m pytest tests/e2e/test_capacity.py -v

# Public apps never evaluate PROJECT/PROFILES or load the competition .env.
APPS ?= website
PUBLIC_ENV ?=
PUBLIC_PROJECT ?= sysfield-public
DEV_HOST ?= 127.0.0.1
WEBSITE_PORT ?= 4321
BENCHMARK_PORT ?= 4322
MATCH_PORT ?= 5173
APP_RUNNER = python3 scripts/app_services.py
APP_SELECTION = --apps $(call shell_quote,$(APPS))
APP_DEPLOY_OPTIONS = --env-file $(call shell_quote,$(ENV_FILE)) --public-project $(call shell_quote,$(PUBLIC_PROJECT)) $(if $(strip $(PUBLIC_ENV)),--public-env $(call shell_quote,$(PUBLIC_ENV)))

.PHONY: dev dev-website dev-benchmark dev-match build-apps deploy-apps stop-apps status-apps logs-apps

dev: ## 启动选定前端开发服务：APPS="website benchmark match"
	$(APP_RUNNER) dev $(APP_SELECTION) --pnpm $(call shell_quote,$(PNPM)) --host $(call shell_quote,$(DEV_HOST)) --website-port $(WEBSITE_PORT) --benchmark-port $(BENCHMARK_PORT) --match-port $(MATCH_PORT)

dev-website: ## 单独开发主站
	$(MAKE) dev APPS=website

dev-benchmark: ## 单独开发评测站
	$(MAKE) dev APPS=benchmark

dev-match: ## 单独开发比赛前端（后端需另行运行）
	$(MAKE) dev APPS=match

build-apps: ## 构建选定前端产物：APPS="website benchmark match"
	$(APP_RUNNER) build $(APP_SELECTION) --pnpm $(call shell_quote,$(PNPM))

deploy-apps: ## 生产构建并启动选定应用；公开站配置用 PUBLIC_ENV
	$(APP_RUNNER) deploy $(APP_SELECTION) $(APP_DEPLOY_OPTIONS)

stop-apps: ## 只停止选定应用入口，保留依赖和数据
	$(APP_RUNNER) stop $(APP_SELECTION) $(APP_DEPLOY_OPTIONS)

status-apps: ## 查看选定应用状态
	$(APP_RUNNER) status $(APP_SELECTION) $(APP_DEPLOY_OPTIONS)

logs-apps: ## 跟踪选定应用日志
	$(APP_RUNNER) logs $(APP_SELECTION) $(APP_DEPLOY_OPTIONS)
