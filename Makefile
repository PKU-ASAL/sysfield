.PHONY: build test test-unit test-module fmt up down clean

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
up:
	docker compose up -d --build

# 停服务，保留数据卷
down:
	docker compose down

# 停服务并删除数据卷（连同 postgres 里的场景、比赛、事件账）
clean:
	docker compose down -v
