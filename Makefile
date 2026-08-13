.PHONY: build test test-integration up down fmt

build:
	go build ./cmd/cyberfield ./cmd/cyberfieldd

test:
	go test ./...

test-integration:
	CYBERFIELD_TEST_DATABASE_URL=$${CYBERFIELD_TEST_DATABASE_URL:-postgres://cyberfield:cyberfield@localhost:5432/cyberfield?sslmode=disable} go test ./tests/integration ./tests/e2e -v

up:
	docker compose -f deployments/compose/compose.yaml up -d postgres

down:
	docker compose -f deployments/compose/compose.yaml down

fmt:
	gofmt -w cmd internal tests
