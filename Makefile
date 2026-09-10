# CyberField 测试与运维命令。
#
# 所有命令都是 ./cyberfield CLI 的薄转发；也可直接 `./cyberfield ...` 或 `make ...`。
#
#   make up [SERVICE=xxx]                                 起全套 / 单点
#   make down [SERVICE=xxx]                               停全套 / 单点
#   make clean                                            停全套 + 删卷
#   make campaign [ACTION=up|down|status|clean] [F=xxx]   比赛（多队多题）
#   make ctfd [ACTION=up|down|status|clean] [F=xxx]        CTFd 计分层（建题/建队）
#   make scenario [ACTION=up|down|status|clean] [S=xxx]   赛题（单队单题）
#   make dsh C=camp T=team S=scenario                      dsh 攻击（走 CTFd 接入 + submit-flag）
#   make reset                                            彻底归零
#
# ACTION 默认 up。

ACTION ?= up
S ?= L1-struts2
F ?= campaigns/campaign.example.yaml
C ?=
T ?=
SERVICE ?=

.PHONY: build test test-unit test-module fmt up deploy down clean \
	scenario campaign ctfd dsh reset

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

up deploy:
	./cyberfield up $(if $(SERVICE),--service $(SERVICE))

down:
	./cyberfield down $(if $(SERVICE),--service $(SERVICE))

clean:
	./cyberfield clean

scenario:
	./cyberfield scenario $(ACTION) $(if $(S),-s $(S))

campaign:
	./cyberfield campaign $(ACTION) $(if $(F),-f $(F))

ctfd:
	./cyberfield ctfd $(ACTION) $(if $(F),-f $(F))

dsh:
	./cyberfield dsh -c $(C) -t $(T) -s $(S)

reset:
	./cyberfield reset
