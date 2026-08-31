.PHONY: build test test-unit test-module test-e2e verify-scenario publish smoke-scenario up down status clean fmt

build:
	go build ./cmd/...

# 默认测试 = 单元测试
test: test-unit

test-unit:
	go test ./...

# 模块测试：Ansible 连接插件 + 赛题节点内的 Python 脚本（不起沙箱）
test-module:
	python3 -m pytest apps/ansible-plugin/tests tests/python -q

# 端到端门：异构拓扑（docker/firecracker/libvirt）+ 完整竞赛流程 + 观测关联
test-e2e:
	sh -n tests/harness/pilot/heterogeneous-e2e.sh
	sh -n tests/harness/pilot/competition-e2e.sh
	sh -n tests/harness/pilot/observation-e2e.sh
	sh tests/harness/pilot/heterogeneous-e2e.sh
	sh tests/harness/pilot/competition-e2e.sh
	sh tests/harness/pilot/observation-e2e.sh

# 校验单个场景目录是否符合导入规范（本地，免后端）
verify-scenario:
	@[ -n "$(SCENARIO)" ] || (echo '用法: make verify-scenario SCENARIO=assets/scenarios/<名>' >&2; exit 1)
	go run ./cmd/cyberfield scenario verify "$(SCENARIO)"

# 发布场景到比赛平台（本机零参数；远端传 API=/TOKEN=）
publish:
	@[ -n "$(SCENARIO)" ] || (echo '用法: make publish SCENARIO=assets/scenarios/<名> [API=...] [TOKEN=...]' >&2; exit 1)
	sh ./scripts/publish-scenario.sh "$(SCENARIO)"

# 冒烟：起一套沙箱，验证赛题能 provision + 初始化成功（不含服务/网络检查）
smoke-scenario:
	@[ -n "$(SCENARIO)" ] || (echo '用法: make smoke-scenario SCENARIO=assets/scenarios/<名>' >&2; exit 1)
	sh ./scripts/smoke-scenario.sh "$(SCENARIO)"

up:
	sh ./scripts/cyberfield-up.sh

down:
	sh ./scripts/cyberfield-down.sh

status:
	sh ./scripts/cyberfield-status.sh

# 完全清理：停容器 + 删 volume + 清运行时状态与密钥（保留引擎资产）
clean:
	sh ./scripts/cyberfield-clean.sh

fmt:
	gofmt -w cmd internal tools tests
