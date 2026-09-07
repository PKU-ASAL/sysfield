# CyberField 测试与运维命令。
#
# 服务生命周期（compose 级）：
#   make up / down / clean       起/停 cyberfieldd+postgres+wg；clean 连数据卷一起删
#
# 赛题生命周期（单队单题，只收敛不跑 dsh）：
#   make scenario-up   S=L1-struts2    发布→建赛(team-a×该题)→开赛→等 ready
#   make scenario-down S=L1-struts2    归档（收敛器 destroy+删元数据）
#   make scenario-clean S=L1-struts2   归档+删 sysbox 元数据+删 DB 记录
#
# 比赛生命周期（多队多题，读 YAML）：
#   make campaign-up   F=campaigns/campaign.example.yaml   读 yaml 部署整场比赛
#   make campaign-down / campaign-clean F=...    归档 / 彻底删
#
# 彻底归零：
#   make reset-all                      清空全部业务数据 + sysbox 全部 cf-* topology

S ?= L1-struts2
F ?= campaigns/campaign.example.yaml

.PHONY: build test test-unit test-module fmt up down clean \
	scenario-up scenario-down scenario-clean \
	campaign-up campaign-down campaign-clean reset-all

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

# 起 postgres + cyberfieldd（首次会 build 镜像）
# compose 在 deploy/cyberfield/，.env 仍在仓库根（--project-directory . 保证读根 .env）。
up:
	docker compose --project-directory . -f deploy/cyberfield/docker-compose.yaml up -d --build

# 停服务，保留数据卷
down:
	docker compose --project-directory . -f deploy/cyberfield/docker-compose.yaml down

# 停服务并删除数据卷（连同 postgres 里的场景、比赛、事件账）
clean:
	docker compose --project-directory . -f deploy/cyberfield/docker-compose.yaml down -v

# ── 赛题（单队单题）───────────────────────────────────────────────────────

scenario-up:
	python3 scripts/scenario.py up $(S)

scenario-down:
	python3 scripts/scenario.py down $(S)

scenario-clean:
	python3 scripts/scenario.py clean $(S)

# ── 比赛（多队多题，YAML）──────────────────────────────────────────────────

campaign-up:
	python3 scripts/deploy_campaign.py up $(F)

campaign-down:
	python3 scripts/deploy_campaign.py down $(F)

campaign-clean:
	python3 scripts/deploy_campaign.py clean $(F)

# ── 彻底归零 ──────────────────────────────────────────────────────────────

reset-all:
	python3 scripts/cleanup.py
