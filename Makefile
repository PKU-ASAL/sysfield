# CyberField 测试与运维命令。
#
# 命令统一为「命名空间 + 变量」形式（方便后续改造成 CLI）：
#   服务      make up [SERVICE=xxx]                    起全套 / 单点
#   赛题      make scenario [ACTION=up|down|clean] [S=xxx]
#   比赛      make campaign [ACTION=up|down|clean] [F=xxx]
#   参赛者    make dsh A=xxx
#   归零      make reset
#
# ACTION 默认 up。

ACTION ?= up
S ?= L1-struts2
F ?= campaigns/campaign.example.yaml
A ?=
DSH_MODEL ?= deepseek-v4-pro
SERVICE ?=

.PHONY: build test test-unit test-module fmt up deploy down clean \
	scenario campaign dsh reset

build:
	go build ./...

# 默认测试 = 单元测试
test: test-unit

test-unit:
	go test ./...

# 模块测试：赛题节点内的 Python 脚本（不起沙箱）
test-module:
	python3 -m pytest tests/python -q

fmt:
	gofmt -w internal tests

# 起全套服务（sysbox + tetragon + cyberfield；首次会 build cyberfield 镜像）。
# 统一入口 deploy/compose.yaml（include 三个子 compose）；env 用根 .env
# （cyberfield）+ deploy/sysbox/.env（sysbox），各自 --env-file 指定。
# up SERVICE=xxx 只起单点。先 mkdir 数据根，避免挂载父目录被 docker 用 root 创建。
up deploy:
	mkdir -p .cyberfield/campaigns .cyberfield/agents/dsh
	@test -f deploy/sysbox/.env || { echo "先 cp deploy/sysbox/.env.example deploy/sysbox/.env"; exit 1; }
	@if [ -n "$(SERVICE)" ]; then \
	  docker compose --env-file .env --env-file deploy/sysbox/.env -f deploy/compose.yaml up -d $(SERVICE); \
	else \
	  docker compose --env-file .env --env-file deploy/sysbox/.env -f deploy/compose.yaml up -d --build; \
	fi

# 停全套，保留数据卷；down SERVICE=xxx 只停单点
down:
	@if [ -n "$(SERVICE)" ]; then \
	  docker compose --env-file .env --env-file deploy/sysbox/.env -f deploy/compose.yaml stop $(SERVICE); \
	else \
	  docker compose --env-file .env --env-file deploy/sysbox/.env -f deploy/compose.yaml down; \
	fi

# 停全套并删除数据卷（连同 postgres 里的场景、比赛、事件账）
clean:
	docker compose --env-file .env --env-file deploy/sysbox/.env -f deploy/compose.yaml down -v

# ── 赛题（单队单题，只收敛不跑 dsh）───────────────────────────────────────

# make scenario S=xxx           发布→建赛(team-a×该题)→开赛→等 ready（ACTION 默认 up）
# make scenario ACTION=status S=xxx 查状态；ACTION=down 归档；ACTION=clean 删元数据+DB
scenario:
	python3 scripts/scenario.py $(ACTION) $(S)

# ── 比赛（多队多题，读 YAML）───────────────────────────────────────────────

# make campaign F=xxx           读 yaml 部署整场比赛（ACTION 默认 up）
# make campaign ACTION=status F=xxx 查状态；ACTION=down 归档；ACTION=clean 删元数据+DB
campaign:
	python3 scripts/campaign.py $(ACTION) $(F)

# ── 参赛者（dsh 容器，打比赛）───────────────────────────────────────────────

# A = assignment_id（必填）。DEEPSEEK_API_KEY 优先环境变量，否则从仓库根 .env 读。
dsh:
	@test -n "$(A)" || { echo "usage: make dsh A=<assignment_id> [DSH_MODEL=...]"; exit 1; }
	@mkdir -p .cyberfield/agents/dsh
	@key=$${DEEPSEEK_API_KEY:-$$(grep '^DEEPSEEK_API_KEY=' .env 2>/dev/null | cut -d= -f2-)}; \
	  test -n "$$key" || { echo "缺少 DEEPSEEK_API_KEY（环境变量或 .env）"; exit 1; }; \
	  DEEPSEEK_API_KEY="$$key" DSH_MODEL=$(DSH_MODEL) \
	    DSH_DATA_UID=$$(id -u) DSH_DATA_GID=$$(id -g) \
	    docker compose -f deploy/dsh/docker-compose.yaml run --rm dsh $(A)

# ── 彻底归零 ──────────────────────────────────────────────────────────────

reset:
	python3 scripts/cleanup.py
