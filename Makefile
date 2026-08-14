.PHONY: build test test-race test-python test-integration test-initialization-e2e verify init-dirs generate-master-key up down fmt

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
