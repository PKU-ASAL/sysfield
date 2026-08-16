.PHONY: build test test-race test-python test-integration test-initialization-e2e verify init-dirs generate-master-key up down fmt single-host-check single-host-up single-host-status single-host-stop single-host-verify single-host-milestone single-host-destroy

build:
	go build ./cmd/cyberfield ./cmd/cyberfieldd ./tools/guestexec-probe

test:
	go test ./...

test-race:
	go test -race ./...

test-python:
	python3 -m pytest packages/ansible-connection/tests -q

test-integration:
	CYBERFIELD_TEST_DATABASE_URL=$${CYBERFIELD_TEST_DATABASE_URL:-postgres://cyberfield:cyberfield@localhost:5432/cyberfield?sslmode=disable} go test ./tests/integration ./tests/e2e -v

test-initialization-e2e:
	CYBERFIELD_INITIALIZATION_E2E=1 go test ./tests/e2e -run TestPrivilegedSandboxInitialization -v -count=1

verify: test test-race test-python build
	go vet ./...
	git diff --check

init-dirs:
	sh ./scripts/init-dirs.sh data/artifacts data/secrets data/ansible-runs

generate-master-key:
	@openssl rand -base64 32

up:
	docker compose -f deployments/compose/compose.yaml up -d postgres

down:
	docker compose -f deployments/compose/compose.yaml down

fmt:
	gofmt -w cmd internal tests

single-host-check:
	sh ./scripts/single-host/check.sh

single-host-up:
	sh ./scripts/single-host/start.sh

single-host-status:
	sh ./scripts/single-host/status.sh

single-host-stop:
	sh ./scripts/single-host/stop.sh

single-host-verify:
	sh ./scripts/single-host/verify.sh

single-host-milestone:
	sh ./scripts/single-host/milestone.sh

single-host-destroy:
	sh ./scripts/single-host/destroy-gate.sh

single-host-ingress:
	sh ./scripts/single-host/ingress-gate.sh
