.PHONY: build test test-race test-python test-scenario-python test-integration test-initialization-e2e web-test web-build verify init-dirs generate-master-key up down compose-env-from-running compose-up compose-down compose-status release-gate pilot-gate pilot-restart-recovery pilot-fault-database pilot-competition-e2e pilot-observation-e2e campaign-L3-easy-e2e fmt ingress-agent-up ingress-agent-down ingress-agent-status

build:
	go build ./cmd/cyberfield ./cmd/cyberfieldd ./tools/guestexec-probe ./tools/compose-env

test:
	go test ./...

test-race:
	go test -race ./...

test-python:
	python3 -m pytest ansible-plugin/tests -q

test-scenario-python:
	python3 -m pytest tests/python -q

web-test:
	npm --prefix web ci
	npm --prefix web test

web-build:
	npm --prefix web ci
	npm --prefix web run build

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

compose-env-from-running:
	go run ./tools/compose-env -project $${CYBERFIELD_COMPOSE_PROJECT:-cyberfield-prod} -output deployments/compose/.env

compose-up:
	sh ./scripts/cyberfield-up.sh

compose-down:
	sh ./scripts/cyberfield-down.sh

compose-status:
	sh ./scripts/cyberfield-status.sh

release-gate: verify
	go test ./tests/contract ./tests/e2e ./tests/integration -count=1
	sh -n scripts/cyberfield-up.sh scripts/cyberfield-down.sh scripts/cyberfield-status.sh scripts/gates/ingress-gate.sh scripts/gates/ingress-prereq.sh scripts/gates/destroy-gate.sh
	docker compose -f deployments/compose/compose.yaml --env-file deployments/compose/.env.example --profile control-plane --profile ingress config >/dev/null

pilot-gate: release-gate
	sh -n scripts/pilot/common.sh scripts/pilot/diagnostics.sh scripts/pilot/restart-recovery.sh scripts/pilot/fault-database.sh scripts/pilot/heterogeneous-e2e.sh scripts/pilot/competition-e2e.sh scripts/pilot/observation-e2e.sh scripts/pilot/campaign-L3-easy-e2e.sh
	sh -n scripts/pilot/observation-e2e.sh
	sh scripts/pilot/restart-recovery.sh
	sh scripts/pilot/fault-database.sh $${CYBERFIELD_PILOT_DB_OUTAGE_SECONDS:-5}
	sh scripts/pilot/heterogeneous-e2e.sh
	sh scripts/pilot/competition-e2e.sh
	sh scripts/pilot/observation-e2e.sh
	sh scripts/pilot/campaign-L3-easy-e2e.sh

pilot-restart-recovery:
	sh scripts/pilot/restart-recovery.sh

pilot-fault-database:
	sh scripts/pilot/fault-database.sh $${CYBERFIELD_PILOT_DB_OUTAGE_SECONDS:-5}

pilot-competition-e2e:
	sh scripts/pilot/competition-e2e.sh

pilot-observation-e2e:
	sh scripts/pilot/observation-e2e.sh

campaign-L3-easy-e2e:
	sh scripts/pilot/campaign-L3-easy-e2e.sh

ingress-agent-up:
	docker compose -f deployments/compose/compose.yaml --profile ingress up -d --build ingress-agent

ingress-agent-down:
	docker compose -f deployments/compose/compose.yaml --profile ingress stop ingress-agent

ingress-agent-status:
	docker compose -f deployments/compose/compose.yaml --profile ingress ps ingress-agent

fmt:
	gofmt -w cmd internal tests

