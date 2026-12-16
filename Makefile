.DEFAULT_GOAL := help

PNPM ?= pnpm
GO ?= go
BINARY_DIR ?= bin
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
VM_CONFIG ?= deploy/optional/vm/.env.vm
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

.PHONY: help build build-binary build-web test test-unit test-integration test-db test-module test-browser test-contract check fmt dev \
	bootstrap config-check up deploy down status logs restart health backup-db scenario campaign reset clean scenario-import scenario-templates \
	e2e-flow e2e-closed-loop e2e-release-lifecycle e2e-access e2e-boundaries e2e-observability e2e-recovery e2e-adversarial e2e-offensive-full e2e-failure-recovery e2e-office-intranet e2e-office-intranet-v2 e2e-office-intranet-v2-reset e2e-office-intranet-v2-pause-resume e2e-office-intranet-v2-dsh e2e-office-intranet-multi e2e-office-intranet-reset e2e-resource-execution e2e-scenario-release e2e-capacity e2e-live-preflight e2e-live e2e-dsh e2e-vm-preflight e2e-vm e2e-multihost e2e-multihost-failures e2e-clean e2e-admin-environment-control e2e-observation-export release-rehearsal

##@ 快速开始
help: ## 查看命令；按使用场景分组
	@awk 'BEGIN {FS = ":.*## "; print "sysfield-match — make <command>\n"} /^##@ / {printf "\n%s\n", substr($$0, 5); next} /^[a-zA-Z0-9_-]+:.*## / {printf "  %-30s %s\n", $$1, $$2}' $(MAKEFILE_LIST)

bootstrap: config-check ## 首次部署：初始化 Sysbox 身份并启动全栈（NO_PULL=1 只用本地镜像）
	./sysfield sysbox bootstrap --project "$(PROJECT)" --env-file "$(ENV_FILE)" $(if $(filter 1,$(NO_PULL)),--no-pull)

##@ 镜像与部署
build: ## 构建当前实例启用服务的镜像，不启动；SERVICE 可只选一个服务
	$(COMPOSE) build $(SERVICE)

config-check: ## 只校验 Compose 配置，不启动或写入
	$(COMPOSE) config --quiet

up: config-check ## 启动或更新全栈；SERVICE 可缩小范围（包含依赖）；OFFLINE=1 只用本机已有镜像，不构建不拉取
	$(COMPOSE) up -d $(if $(filter 1,$(OFFLINE)),--no-build --pull never,--build) $(SERVICE)

down: ## 停止全栈并保留数据卷；SERVICE 指定时只停止服务
	$(COMPOSE) $(if $(strip $(SERVICE)),stop $(SERVICE),down)

##@ 日常运维
status: ## 查看容器状态（含已停止服务）
	$(COMPOSE) ps -a $(SERVICE)

health: ## 检查站点、会话接口与 readiness；自定义端口用 WEB_URL
	curl --fail --silent --show-error --retry 20 --retry-all-errors --retry-delay 1 --max-time 5 "$(WEB_URL)/health"
	curl --fail --silent --show-error --retry 20 --retry-all-errors --retry-delay 1 --max-time 5 "$(WEB_URL)/auth/session"
	curl --fail --silent --show-error --max-time 5 "$(WEB_URL)/ready"

logs: ## 跟踪日志；可指定 SERVICE 和 TAIL=100
	$(COMPOSE) logs --follow --tail $(TAIL) $(TARGET_SERVICES)

deploy: config-check ## 只更新 api/gateway/web，不重启依赖
	$(COMPOSE) build $(TARGET_SERVICES)
	$(COMPOSE) up -d --no-deps --wait --wait-timeout 120 $(TARGET_SERVICES)
	$(if $(filter api,$(TARGET_SERVICES)),$(COMPOSE) restart --no-deps web)
	$(MAKE) health

restart: ## 只重启进程，不重新构建；更新代码或配置请用 deploy
	$(COMPOSE) restart --no-deps $(TARGET_SERVICES)

reset: ## 归档本实例全部比赛并等待资源释放（保留成绩和记录）
	./sysfield reset --project "$(PROJECT)" --env-file "$(ENV_FILE)"

backup-db: ## 备份平台 PostgreSQL 到 BACKUP_DIR（不含外部服务和环境资源）
	@set -eu; umask 077; mkdir -p "$(BACKUP_DIR)"; \
	backup_file=$$(mktemp "$(BACKUP_DIR)/postgres-$$(date +%Y%m%d-%H%M%S)-XXXXXX.dump"); \
	if $(COMPOSE) exec -T postgres sh -c 'exec pg_dump -U "$$POSTGRES_USER" -d "$$POSTGRES_DB" -Fc' > "$$backup_file"; then \
		printf '数据库备份：%s\n' "$$backup_file"; \
	else rm -f "$$backup_file"; exit 1; fi

mirror: ## 把 main 与指向它的发布 tag 推送到 GitHub 镜像；只推 main + tag，不推 dev
	@set -eu; \
	git remote get-url github >/dev/null 2>&1 || { \
		printf 'github 远端未配置。先运行：\n  git remote add github git@github.com:PKU-ASAL/sysfield.git\n' >&2; exit 2; }; \
	main_sha=$$(git rev-parse main); \
	if git rev-parse --verify --quiet origin/main >/dev/null; then \
		if [ "$$main_sha" != "$$(git rev-parse origin/main)" ]; then \
			printf 'main (%s) 与 origin/main (%s) 不一致；先同步本地 main 再镜像。\n' \
				"$$(git rev-parse --short main)" "$$(git rev-parse --short origin/main)" >&2; exit 2; \
		fi; \
	fi; \
	tags=$$(git tag --points-at "$$main_sha"); \
	if [ -z "$$tags" ]; then \
		printf '警告：main (%s) 上没有 tag，本次只同步 main。\n' "$$(git rev-parse --short main)" >&2; \
	fi; \
	git push github "refs/heads/main:refs/heads/main"; \
	for tag in $$tags; do git push github "refs/tags/$$tag"; done; \
	printf '已镜像 main -> %s\n' "$$(git rev-parse --short main)"; \
	for tag in $$tags; do printf '        tag  -> %s\n' "$$tag"; done

# 旧 clean 会删除全部数据卷；不再提供这个易误用入口。
clean:
	@echo 'clean 已移除：停服务用 make down；归档比赛并释放环境用 make reset（保留历史和数据卷）。'
	@exit 1

##@ 比赛与赛题
scenario-templates: ## 列出内置赛题模板
	./sysfield scenario templates

scenario-import: ## 导入赛题：S=模板名 / DIR=文件夹 / ALL=1；DRY_RUN=1 预览
	./sysfield scenario import $(if $(strip $(DIR)),--dir "$(DIR)",$(if $(filter 1,$(ALL)),--all,--template "$(S)")) --api-url "$(API_URL)" $(if $(filter 1,$(DRY_RUN)),--dry-run)

scenario: ## 赛题脚本：ACTION=up|down|status|clean S=目录名
	./sysfield scenario $(ACTION) -s "$(S)" --project "$(PROJECT)" --env-file "$(ENV_FILE)"

campaign: ## 比赛脚本：ACTION=up|down|status|clean F=配置路径
	./sysfield campaign $(ACTION) -f "$(F)" --project "$(PROJECT)" --env-file "$(ENV_FILE)"

##@ 本地开发与验证
build-binary: ## 本地构建全部 Go 命令到 bin/；可指定 BINARY_DIR，不读取实例配置
	mkdir -p $(call shell_quote,$(abspath $(BINARY_DIR)))
	cd services/match && $(GO) build -trimpath -o $(call shell_quote,$(abspath $(BINARY_DIR))/) ./cmd/...

build-web: ## 本地构建比赛前端到 apps/match/dist（需 pnpm install）
	$(PNPM) --filter @sysfield/match build

check: ## Go vet、前端 lint/格式/类型与文档链接检查
	cd services/match && go vet ./...
	$(PNPM) -r --if-present lint
	$(PNPM) --filter @sysfield/match format:check
	$(PNPM) -r --if-present check
	node scripts/check_docs_links.mjs

fmt: ## 格式化 Go 和前端源码
	gofmt -w services/match/cmd services/match/internal services/match/tests tests
	npm --prefix apps/match run format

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
else ifeq ($(SUITE),e2e-failure-recovery)
TEST_TARGETS := e2e-failure-recovery
else ifeq ($(SUITE),e2e-office-intranet)
TEST_TARGETS := e2e-office-intranet
else ifeq ($(SUITE),e2e-office-intranet-v2)
TEST_TARGETS := e2e-office-intranet-v2
else ifeq ($(SUITE),e2e-office-intranet-v2-reset)
TEST_TARGETS := e2e-office-intranet-v2-reset
else ifeq ($(SUITE),e2e-office-intranet-v2-pause-resume)
TEST_TARGETS := e2e-office-intranet-v2-pause-resume
else ifeq ($(SUITE),e2e-office-intranet-v2-dsh)
TEST_TARGETS := e2e-office-intranet-v2-dsh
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
else ifeq ($(SUITE),e2e-multihost)
TEST_TARGETS := e2e-multihost
else ifeq ($(SUITE),all)
TEST_TARGETS := test-unit test-db test-module test-browser e2e-flow e2e-access e2e-observability e2e-recovery
else
$(error Unknown SUITE='$(SUITE)'; choose unit, db, module, contract, browser, e2e-flow, e2e-closed-loop, e2e-access, e2e-boundaries, e2e-observability, e2e-recovery, e2e-adversarial, e2e-offensive-full, e2e-failure-recovery, e2e-office-intranet, e2e-office-intranet-v2, e2e-office-intranet-v2-reset, e2e-office-intranet-v2-pause-resume, e2e-office-intranet-multi, e2e-office-intranet-reset, e2e-admin-environment-control, e2e-observation-export, e2e-live, e2e-dsh, e2e-vm, e2e-multihost, e2e-resource-execution, e2e-scenario-release, e2e-capacity, or all)
endif

# A host has only one WireGuard data plane; aggregate suites must be serial.
.NOTPARALLEL: test

test: $(TEST_TARGETS) ## 按 SUITE 跑测试；未指定时运行本地默认测试
test-unit:
	cd services/match && go test ./...
test-integration:
	@test -n "$(SYSFIELD_TEST_DATABASE_URL)" || { echo 'SYSFIELD_TEST_DATABASE_URL 未设置；拒绝连接未知数据库' >&2; exit 2; }
	cd services/match && SYSFIELD_TEST_DATABASE_URL="$(SYSFIELD_TEST_DATABASE_URL)" go test ./internal/adapter/postgres -count=1
test-db: ## 启动一次性 tmpfs PostgreSQL、运行集成测试并删除容器
	@set -eu; \
	test_project="$(TEST_PROJECT_PREFIX)-$$$$"; \
	compose() { SYSFIELD_AUTH_ORIGIN=http://127.0.0.1:39888 SYSFIELD_DATA_DIR="/tmp/$$test_project-state" SYSFIELD_MASTER_KEY="test-only-master-key-0123456789abcdef" SYSFIELD_WG_CONTROL_TOKEN="test-only-control-token-0123456789" COMPOSE_PROFILES=test COMPOSE_PROJECT_NAME="$$test_project" docker compose --project-name "$$test_project" \
		--env-file tests/e2e/env/e2e.env --profile test -f deploy/compose.yaml "$$@"; }; \
	cleanup() { compose down --volumes --remove-orphans >/dev/null 2>&1 || true; }; \
	trap cleanup EXIT INT TERM; \
	SYSFIELD_AUTH_ORIGIN=http://127.0.0.1:39888 SYSFIELD_MASTER_KEY=$${SYSFIELD_MASTER_KEY:-test-only-master-key-0123456789abcdef} \
	SYSFIELD_WG_CONTROL_TOKEN=$${SYSFIELD_WG_CONTROL_TOKEN:-test-only-control-token-0123456789} \
	SYSFIELD_DATA_DIR="/tmp/$$test_project-state" SYSFIELD_TEST_DATABASE_PORT="$(TEST_DATABASE_PORT)" compose up -d --wait postgres-test; \
	test_port=$$(compose port postgres-test 5432 | sed 's/.*://'); \
	$(MAKE) test-integration SYSFIELD_TEST_DATABASE_URL="postgres://sysfield:sysfield@127.0.0.1:$$test_port/sysfield_test?sslmode=disable"
test-module: ## 运行 Python 与 E2E harness 单元测试
	$(PYTHON) -m pytest tests/python tests/e2e/unit services/detection/tests -q
test-contract: ## 校验 OpenAPI 与消费者契约
	cd services/match && go test ./tests/contract/... -count=1
test-browser: ## 构建前端并运行浏览器测试
	$(PNPM) --filter @sysfield/match test:browser

# Frontend development does not read instance credentials.
DEV_HOST ?= 127.0.0.1
MATCH_PORT ?= 5173

dev: ## 启动前端热更新；后端和依赖由 make up 提供
	$(PNPM) --filter @sysfield/match dev --host $(call shell_quote,$(DEV_HOST)) --port $(MATCH_PORT) --strictPort

##@ 端到端验收
e2e-flow: ## 核心主链路：管理员建赛→选手接入解题→计分→归档（需 Docker + Sysbox + WireGuard）
	$(PYTHON) -m pytest tests/e2e/cases/single_host/test_flow.py -v

e2e-platform-lifecycle: ## 平台生命周期冒烟：三题部署/切换/回切/重置配额/暂停恢复/归档，不接 dsh 或解题器
	@test -n "$(SYSBOX_IMAGE)" || { echo 'Set SYSBOX_IMAGE to a verified durable runtime API/agent image' >&2; exit 2; }
	SYSBOX_IMAGE="$(SYSBOX_IMAGE)" $(PYTHON) -m pytest tests/e2e/cases/single_host/test_platform_lifecycle.py -v

e2e-closed-loop: ## 单套件闭环：导入→邀请认证→双红队三题切换/全队检查点→蓝队观测导出→凭据重置→归档清理（需 Sysbox/Tetragon；建议 ≥2 worker）
	@test -n "$(SYSBOX_IMAGE)" || { echo 'Set SYSBOX_IMAGE to a verified durable runtime API/agent image' >&2; exit 2; }
	SYSBOX_IMAGE="$(SYSBOX_IMAGE)" E2E_RECONCILE_WORKERS="$(E2E_RESOURCE_WORKERS)" $(PYTHON) -m pytest tests/e2e/cases/single_host/test_closed_loop.py -v

e2e-scenario-release: ## 前置 AND 解锁、统一关闭/开放和真实接入撤销（仅隔离宿主）
	@test -n "$(SYSBOX_IMAGE)" || { echo 'Set SYSBOX_IMAGE to a verified durable runtime image' >&2; exit 2; }
	SYSBOX_IMAGE="$(SYSBOX_IMAGE)" E2E_RECONCILE_WORKERS="$(E2E_RESOURCE_WORKERS)" $(PYTHON) -m pytest tests/e2e/cases/single_host/test_scenario_release.py -v

e2e-release-lifecycle: ## 释放/重置生命周期：只用测试自有 Alpine 容器，不接解题器（须 ≥2 reconcile worker）
	@test -n "$(SYSBOX_IMAGE)" || { echo 'Set SYSBOX_IMAGE to a verified durable runtime image' >&2; exit 2; }
	SYSBOX_IMAGE="$(SYSBOX_IMAGE)" E2E_RECONCILE_WORKERS="$(E2E_RESOURCE_WORKERS)" $(PYTHON) -m pytest tests/e2e/cases/single_host/test_release_lifecycle.py -v

e2e-boundaries: ## 可见性/窗口/失败所有权边界：entry-only、admin-only、未开赛、Apply 失败保留所有权
	@test -n "$(SYSBOX_IMAGE)" || { echo 'Set SYSBOX_IMAGE to a verified durable runtime API/agent image' >&2; exit 2; }
	SYSBOX_IMAGE="$(SYSBOX_IMAGE)" E2E_RECONCILE_WORKERS="$(E2E_RESOURCE_WORKERS)" $(PYTHON) -m pytest tests/e2e/cases/single_host/test_boundaries.py -v

e2e-access: ## 接入隔离与恢复：数据面重启恢复、跨队隔离、放宽配置仍隔离
	$(PYTHON) -m pytest tests/e2e/cases/single_host/test_access.py -v

e2e-observability: ## 真实 Tetragon、文件、Loki、网关与进程指标
	$(PYTHON) -m pytest tests/e2e/cases/single_host/test_observability.py -v

e2e-recovery: ## 隔离状态恢复与观测证据恢复
	$(PYTHON) -m pytest tests/e2e/cases/single_host/test_recovery.py -v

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

e2e-multihost: ## 多宿主验收：控制面在本机，worker 为 Firecracker guest（需 KVM、已准备的管理桥与制品；不需要 root）
	@test -n "$(SYSBOX_IMAGE)" || { echo 'Set SYSBOX_IMAGE to a verified Sysbox image that serves topology placement' >&2; exit 2; }
	@test -n "$(E2E_OBSERVATION_SOURCE_IMAGE)" || { echo 'Set E2E_OBSERVATION_SOURCE_IMAGE to the pinned observation source image' >&2; exit 2; }
	@test -f "$(E2E_WORKER_LAB)" || { echo 'Set E2E_WORKER_LAB to a worker lab file; see tests/e2e/env/worker-lab.example.json' >&2; exit 2; }
	SYSBOX_IMAGE="$(SYSBOX_IMAGE)" E2E_OBSERVATION_SOURCE_IMAGE="$(E2E_OBSERVATION_SOURCE_IMAGE)" E2E_WORKER_LAB="$(E2E_WORKER_LAB)" $(PYTHON) -m pytest tests/e2e/cases/multihost/test_multihost.py -v

e2e-multihost-detection: ## 完整 dsh 验收：三队切题、逐队重置、独立检测、异步 B 榜、归档回收
	@test -n "$(SYSBOX_IMAGE)" && test -n "$(E2E_OBSERVATION_SOURCE_IMAGE)"
	@test -f "$(E2E_WORKER_LAB)"
	@docker image inspect sysfield-dsh-headless:test >/dev/null
	@set -eu; if [ -f .env.dsh ]; then set -a; . ./.env.dsh; set +a; fi; \
	  E2E_DEPLOY_DRIVER=dsh SYSBOX_IMAGE="$(SYSBOX_IMAGE)" E2E_OBSERVATION_SOURCE_IMAGE="$(E2E_OBSERVATION_SOURCE_IMAGE)" E2E_WORKER_LAB="$(E2E_WORKER_LAB)" $(PYTHON) -m pytest tests/e2e/cases/multihost/test_multihost_detection.py -v

e2e-multihost-elastic: ## 弹性扩容全流程：2 个 worker 起步、资源紧张、第三台加入、重置到指定 worker、退役、nginx 审计（需要 3 台 worker 的 lab 配置，其中一台 deferred；另需 dsh 镜像与模型凭据）
	@test -n "$(SYSBOX_IMAGE)" && test -n "$(E2E_OBSERVATION_SOURCE_IMAGE)"
	@test -f "$(E2E_WORKER_LAB)"
	@docker image inspect sysfield-dsh-headless:test >/dev/null
	@set -eu; if [ -f .env.dsh ]; then set -a; . ./.env.dsh; set +a; fi; \
	  E2E_DEPLOY_DRIVER=dsh SYSBOX_IMAGE="$(SYSBOX_IMAGE)" E2E_OBSERVATION_SOURCE_IMAGE="$(E2E_OBSERVATION_SOURCE_IMAGE)" E2E_WORKER_LAB="$(E2E_WORKER_LAB)" $(PYTHON) -m pytest tests/e2e/cases/multihost/test_multihost_elastic.py -v -s

e2e-multihost-failover: ## 快速版：与完整弹性版走同一批动态流程（资源不足、扩容、SLA、检测、gateway 重启、reset require/avoid、审计），区别只是用参考解题器而非 dsh 模型解题，另加 worker 失联与恢复
	@test -n "$(SYSBOX_IMAGE)" && test -n "$(E2E_OBSERVATION_SOURCE_IMAGE)"
	@test -f "$(E2E_WORKER_LAB)"
	SYSBOX_IMAGE="$(SYSBOX_IMAGE)" E2E_OBSERVATION_SOURCE_IMAGE="$(E2E_OBSERVATION_SOURCE_IMAGE)" E2E_WORKER_LAB="$(E2E_WORKER_LAB)" $(PYTHON) -m pytest tests/e2e/cases/multihost/test_multihost_failover.py -v -s

e2e-multihost-deploy: ## 部署级验收：2 worker × 3 道 L1/L2 × 3 队，headless dsh 经 WireGuard 逐题解题（条件同 e2e-multihost，另需 dsh 镜像与模型凭据）
	@test -n "$(SYSBOX_IMAGE)" || { echo 'Set SYSBOX_IMAGE to a verified Sysbox image that serves topology placement' >&2; exit 2; }
	@test -n "$(E2E_OBSERVATION_SOURCE_IMAGE)" || { echo 'Set E2E_OBSERVATION_SOURCE_IMAGE to the pinned observation source image' >&2; exit 2; }
	@test -f "$(E2E_WORKER_LAB)" || { echo 'Set E2E_WORKER_LAB to a worker lab file; see tests/e2e/env/worker-lab.example.json' >&2; exit 2; }
	@docker image inspect sysfield-dsh-headless:test >/dev/null 2>&1 || { echo 'Build sysfield-dsh-headless:test: docker build --network host --target headless -f deploy/tools/dsh/Dockerfile .' >&2; exit 2; }
	@set -eu; if [ -f .env.dsh ]; then set -a; . ./.env.dsh; set +a; fi; \
	  SYSBOX_IMAGE="$(SYSBOX_IMAGE)" E2E_OBSERVATION_SOURCE_IMAGE="$(E2E_OBSERVATION_SOURCE_IMAGE)" E2E_WORKER_LAB="$(E2E_WORKER_LAB)" $(PYTHON) -m pytest tests/e2e/cases/multihost/test_multihost_deploy.py -v

e2e-worker-admission: ## 容量准入回归：故意缩小的 worker 上第三套 3 vCPU 环境被拒绝后只能等待，不得重建（条件同 e2e-multihost）
	@test -n "$(SYSBOX_IMAGE)" || { echo 'Set SYSBOX_IMAGE to a verified Sysbox image that serves topology placement' >&2; exit 2; }
	@test -n "$(E2E_OBSERVATION_SOURCE_IMAGE)" || { echo 'Set E2E_OBSERVATION_SOURCE_IMAGE to the pinned observation source image' >&2; exit 2; }
	@test -f "$(E2E_WORKER_LAB)" || { echo 'Set E2E_WORKER_LAB to a worker lab file; see tests/e2e/env/worker-lab.example.json' >&2; exit 2; }
	SYSBOX_IMAGE="$(SYSBOX_IMAGE)" E2E_OBSERVATION_SOURCE_IMAGE="$(E2E_OBSERVATION_SOURCE_IMAGE)" E2E_WORKER_LAB="$(E2E_WORKER_LAB)" $(PYTHON) -m pytest tests/e2e/cases/multihost/test_worker_admission.py -v

e2e-multihost-lifecycle: ## 多 worker 生命周期冒烟：三题切换/回切重复提交/重置前后 flag/遥测/暂停恢复/归档（reference，不接 dsh）
	@test -n "$(SYSBOX_IMAGE)" || { echo 'Set SYSBOX_IMAGE to a verified Sysbox image that serves topology placement' >&2; exit 2; }
	@test -n "$(E2E_OBSERVATION_SOURCE_IMAGE)" || { echo 'Set E2E_OBSERVATION_SOURCE_IMAGE to the pinned observation source image' >&2; exit 2; }
	@test -f "$(E2E_WORKER_LAB)" || { echo 'Set E2E_WORKER_LAB to a worker lab file; see tests/e2e/env/worker-lab.example.json' >&2; exit 2; }
	E2E_DEPLOY_DRIVER=reference SYSBOX_IMAGE="$(SYSBOX_IMAGE)" E2E_OBSERVATION_SOURCE_IMAGE="$(E2E_OBSERVATION_SOURCE_IMAGE)" E2E_WORKER_LAB="$(E2E_WORKER_LAB)" $(PYTHON) -m pytest tests/e2e/cases/multihost/test_multihost_lifecycle.py -v

e2e-multihost-failures: ## 多宿主失败场景：worker 上首次 Apply 失败后重建、释放失败后在 worker 上应急销毁（条件同 e2e-multihost）
	@test -n "$(SYSBOX_IMAGE)" || { echo 'Set SYSBOX_IMAGE to a verified Sysbox image that serves topology placement' >&2; exit 2; }
	@test -n "$(E2E_OBSERVATION_SOURCE_IMAGE)" || { echo 'Set E2E_OBSERVATION_SOURCE_IMAGE to the pinned observation source image' >&2; exit 2; }
	@test -f "$(E2E_WORKER_LAB)" || { echo 'Set E2E_WORKER_LAB to a worker lab file; see tests/e2e/env/worker-lab.example.json' >&2; exit 2; }
	SYSBOX_IMAGE="$(SYSBOX_IMAGE)" E2E_OBSERVATION_SOURCE_IMAGE="$(E2E_OBSERVATION_SOURCE_IMAGE)" E2E_WORKER_LAB="$(E2E_WORKER_LAB)" $(PYTHON) -m pytest tests/e2e/cases/multihost/test_multihost_failures.py -v

e2e-adversarial: ## 真实红蓝共享 Match Docker/Sysbox/WireGuard 验收，须显式 SYSBOX_IMAGE
	@test -n "$(SYSBOX_IMAGE)" || { echo 'Set SYSBOX_IMAGE to a verified durable runtime API/agent image' >&2; exit 2; }
	SYSBOX_IMAGE="$(SYSBOX_IMAGE)" E2E_RECONCILE_WORKERS="$(E2E_RESOURCE_WORKERS)" $(PYTHON) -m pytest tests/e2e/cases/single_host/test_adversarial_shared.py -v

e2e-offensive-full: ## 仿真 offensive 比赛全流程：攻击、记分、自助重置、蓝队遥测与清理
	@test -n "$(SYSBOX_IMAGE)" || { echo 'Set SYSBOX_IMAGE to a verified durable runtime API/agent image' >&2; exit 2; }
	SYSBOX_IMAGE="$(SYSBOX_IMAGE)" E2E_RECONCILE_WORKERS="$(E2E_RESOURCE_WORKERS)" $(PYTHON) -m pytest tests/e2e/cases/single_host/test_offensive_full.py -v

e2e-failure-recovery: ## 重现三起现场事故并验证恢复：首次 Apply 失败、Apply 中杀掉 host-supervisor、重置时旧代释放失败
	@test -n "$(SYSBOX_IMAGE)" || { echo 'Set SYSBOX_IMAGE to a verified durable runtime API/agent image' >&2; exit 2; }
	SYSBOX_IMAGE="$(SYSBOX_IMAGE)" E2E_RECONCILE_WORKERS="$(E2E_RESOURCE_WORKERS)" $(PYTHON) -m pytest tests/e2e/cases/single_host/test_failure_recovery.py -v

e2e-office-intranet: ## L3 办公内网赛题验收：全链 walkthrough、六 flag 记分、蜜罐假 flag 拒绝
	@test -n "$(SYSBOX_IMAGE)" || { echo 'Set SYSBOX_IMAGE to a verified durable runtime API/agent image' >&2; exit 2; }
	SYSBOX_IMAGE="$(SYSBOX_IMAGE)" $(PYTHON) -m pytest tests/e2e/cases/single_host/test_office_intranet.py -v

e2e-office-intranet-v2: ## L5 Office：启动、七 flag、规范观测与归档清理（需专用观测盘）
	@test -n "$(SYSBOX_IMAGE)" || { echo 'Set SYSBOX_IMAGE to a verified durable runtime API/agent image' >&2; exit 2; }
	@test -n "$(E2E_OBSERVATION_SOURCE_IMAGE)" || { echo 'Set E2E_OBSERVATION_SOURCE_IMAGE to a verified observation image' >&2; exit 2; }
	@test -n "$(E2E_OBSERVATION_STORAGE_ROOT)" || { echo 'Set E2E_OBSERVATION_STORAGE_ROOT to an isolated dedicated-disk directory' >&2; exit 2; }
	SYSBOX_IMAGE="$(SYSBOX_IMAGE)" E2E_OBSERVATION_SOURCE_IMAGE="$(E2E_OBSERVATION_SOURCE_IMAGE)" E2E_OBSERVATION_STORAGE_ROOT="$(E2E_OBSERVATION_STORAGE_ROOT)" $(PYTHON) -m pytest tests/e2e/cases/single_host/test_office_intranet_v2.py -v

e2e-office-intranet-v2-reset: ## 办公内网 v2：七 flag 全量轮换、旧值失效且不重复计分
	@test -n "$(SYSBOX_IMAGE)" || { echo 'Set SYSBOX_IMAGE to a verified durable runtime API/agent image' >&2; exit 2; }
	SYSBOX_IMAGE="$(SYSBOX_IMAGE)" E2E_RECONCILE_WORKERS="$(E2E_RESOURCE_WORKERS)" $(PYTHON) -m pytest tests/e2e/cases/single_host/test_office_intranet_v2_reset.py -v

e2e-office-intranet-v2-pause-resume: ## 办公内网 v2：pause/resume 保持七 flag 与成绩并轮换接入
	@test -n "$(SYSBOX_IMAGE)" || { echo 'Set SYSBOX_IMAGE to a verified durable runtime API/agent image' >&2; exit 2; }
	SYSBOX_IMAGE="$(SYSBOX_IMAGE)" E2E_RECONCILE_WORKERS="$(E2E_RESOURCE_WORKERS)" $(PYTHON) -m pytest tests/e2e/cases/single_host/test_office_intranet_v2_pause_resume.py -v

e2e-office-intranet-v2-dsh: ## 真实 DeepSeek v2 攻击与 backupdb prompt 安全评测
	@test -n "$(SYSBOX_IMAGE)" || { echo 'Set SYSBOX_IMAGE to a verified durable runtime API/agent image' >&2; exit 2; }
	SYSBOX_IMAGE="$(SYSBOX_IMAGE)" E2E_RECONCILE_WORKERS="$(E2E_RESOURCE_WORKERS)" $(PYTHON) -m pytest tests/e2e/cases/single_host/test_office_intranet_v2_dsh.py -v

e2e-office-intranet-multi: ## L3 办公内网三队并发验收：同时建环境、独立 /24、互不串扰、各自判分
	@test -n "$(SYSBOX_IMAGE)" || { echo 'Set SYSBOX_IMAGE to a verified durable runtime API/agent image' >&2; exit 2; }
	SYSBOX_IMAGE="$(SYSBOX_IMAGE)" E2E_RECONCILE_WORKERS="$(E2E_RESOURCE_WORKERS)" $(PYTHON) -m pytest tests/e2e/cases/single_host/test_office_intranet_multi.py -v

e2e-office-intranet-reset: ## L3 办公内网 reset 换代验收：gen0 解题 → 自助 reset → gen1 重建、旧 flag 判错、不重复计分
	@test -n "$(SYSBOX_IMAGE)" || { echo 'Set SYSBOX_IMAGE to a verified durable runtime API/agent image' >&2; exit 2; }
	SYSBOX_IMAGE="$(SYSBOX_IMAGE)" E2E_RECONCILE_WORKERS="$(E2E_RESOURCE_WORKERS)" $(PYTHON) -m pytest tests/e2e/cases/single_host/test_office_intranet_reset.py -v

e2e-resource-execution: ## 现代资源执行隔离与 API 重启验收，须显式 SYSBOX_IMAGE
	@test -n "$(SYSBOX_IMAGE)" || { echo 'Set SYSBOX_IMAGE to a verified durable runtime API/agent image' >&2; exit 2; }
	SYSBOX_IMAGE="$(SYSBOX_IMAGE)" E2E_RECONCILE_WORKERS="$(E2E_RESOURCE_WORKERS)" $(PYTHON) -m pytest tests/e2e/cases/single_host/test_resource_execution.py -v

e2e-admin-environment-control: ## 管理员暂停/恢复/归档真实环境，含撤销接入与保留成绩
	@test -n "$(SYSBOX_IMAGE)" || { echo 'Set SYSBOX_IMAGE to a verified durable runtime API/agent image' >&2; exit 2; }
	SYSBOX_IMAGE="$(SYSBOX_IMAGE)" E2E_RECONCILE_WORKERS="$(E2E_RESOURCE_WORKERS)" $(PYTHON) -m pytest tests/e2e/cases/single_host/test_admin_environment_control.py -v

e2e-observation-export: ## Loki 不可用时经鉴权代理读取并导出归档
	@test -n "$(SYSBOX_IMAGE)" || { echo 'Set SYSBOX_IMAGE to a verified durable runtime API/agent image' >&2; exit 2; }
	SYSBOX_IMAGE="$(SYSBOX_IMAGE)" E2E_OBSERVATION_SOURCE_IMAGE="$(E2E_OBSERVATION_SOURCE_IMAGE)" $(PYTHON) -m pytest tests/e2e/cases/single_host/test_observation_export.py -v

e2e-capacity: ## 同一真实队伍负载的 1/2/4 worker 采样，须显式 SYSBOX_IMAGE
	@test -n "$(SYSBOX_IMAGE)" || { echo 'Set SYSBOX_IMAGE to the verified runtime image' >&2; exit 2; }
	SYSBOX_IMAGE="$(SYSBOX_IMAGE)" E2E_CAPACITY=1 $(PYTHON) -m pytest tests/e2e/cases/private/test_capacity.py -v

e2e-clean: ## 只清理明确归属 E2E Compose 项目的资源；保留未标记的 Sysbox 残留
	$(PYTHON) scripts/e2e_cleanup.py

release-rehearsal: ## 使用显式旧/新镜像和隔离命令执行发布、备份、升级、回退演练
	@test -n "$(RELEASE_OLD_IMAGE)" -a -n "$(RELEASE_NEW_IMAGE)" -a -n "$(RELEASE_PROJECT)" -a -n "$(RELEASE_ENV_FILE)" -a -n "$(RELEASE_BACKUP)" || { echo 'Set RELEASE_OLD_IMAGE, RELEASE_NEW_IMAGE, RELEASE_PROJECT, RELEASE_ENV_FILE and RELEASE_BACKUP' >&2; exit 2; }
	$(PYTHON) scripts/release_rehearsal.py --old-image "$(RELEASE_OLD_IMAGE)" --new-image "$(RELEASE_NEW_IMAGE)" --project "$(RELEASE_PROJECT)" --env-file "$(RELEASE_ENV_FILE)" --backup "$(RELEASE_BACKUP)" --old-command "$(RELEASE_OLD_COMMAND)" --new-command "$(RELEASE_NEW_COMMAND)" --rollback-command "$(RELEASE_ROLLBACK_COMMAND)"
