# Single-Host Product Milestone Design

## 1. Purpose

This milestone proves CyberField as a runnable single-host Sandbox product before adding a web frontend. It executes the existing PostgreSQL/River and Sysbox/Ansible paths for real, retains two independently initialized Sandbox instances for inspection, exposes stable backend APIs and Prometheus metrics, and adds a competition extension without introducing competition concepts into CyberField core.

## 2. Scope

The milestone delivers, in order:

1. real PostgreSQL/River initialization recovery;
2. real Sysbox Agent, Docker provider, and Ansible Connection Plugin execution;
3. one Scenario Revision with two retained Sandbox instances;
4. API-first backend product surfaces and Prometheus metrics;
5. an optional Prometheus Compose service and alert rules;
6. a minimal competition extension containing Team, Challenge, Assignment, and Team-to-Sandbox allocation.

A React frontend is explicitly deferred. Submission, Judge, Score, Match, reset, retry, unquarantine, and destroy APIs are outside this milestone.

## 3. Delivery Strategy

Work proceeds as vertical, independently testable milestones:

```text
real infrastructure
  -> two-Sandbox retained environment
  -> backend API and metrics
  -> competition extension
```

Infrastructure failures block later stages. Tests must not turn authentication, protocol, or server failures into skipped success. Existing machine resources whose ownership is unknown are not deleted or recreated.

## 4. Single-Host Deployment

The deployment contains PostgreSQL 16, Sysbox API, a Sysbox Agent with Docker capability, CyberField API and Worker in `all` mode, and Prometheus through an optional Compose profile.

Existing healthy services may be reused. Port conflicts use documented alternate ports. Runtime directories remain separate and private:

```text
data/artifacts
data/secrets
data/ansible-runs
data/runtime
```

Deployment tooling validates ownership and readiness rather than assuming a process is usable because its port is open.

## 5. Real Validation

The PostgreSQL/River integration suite runs with `CYBERFIELD_TEST_DATABASE_URL` and must not skip. It proves Worker restart recovery, generated-value identity reuse, terminal Ready state, transactional verified metadata, and absence of known plaintext from CyberField tables, River jobs, API responses, retained diagnostics, and captured logs.

The privileged initialization E2E runs with `CYBERFIELD_INITIALIZATION_E2E=1` and all documented Sysbox variables. It requires ansible-core 2.21.x, Docker, a live Sysbox API, an online owning Agent, and a healthy Docker-backed topology. Once explicitly enabled and configured, transport, authentication, HTTP, and malformed-response failures are test failures. Only a genuinely absent prerequisite may skip.

## 6. Two-Sandbox Milestone

A small campus-style Scenario Bundle supplies a topology, real services, an idempotent Ansible Playbook, one generated canary, and command-digest verification. One immutable Revision creates two Sandbox instances.

Acceptance requires:

- both Sandboxes reach `ready`;
- each has an independent topology identity;
- each has a distinct generated-value digest and encrypted secret reference;
- neither API nor retained logs contain plaintext or secret references;
- both environments remain running after verification;
- actual API URLs, Sandbox IDs, runtime paths, and stop commands are recorded.

The milestone environment is not automatically destroyed.

## 7. Backend API

Existing Scenario and Sandbox APIs remain authoritative. Product-facing Sandbox responses include lifecycle state, generation, initialization attempt, bundle digest, sanitized error class, generated-value metadata, and an event timeline. They never expose plaintext or `secret_ref`.

The API supports Scenario publication, creation of a requested number of Sandbox instances, Sandbox listing, Sandbox inspection, initialization projection, and event timeline queries. Reset, manual retry, unquarantine, and destroy remain absent.

All endpoints are represented in OpenAPI with bounded pagination, stable error envelopes, and response shapes suitable for a future React client.

## 8. Prometheus Observability

CyberField exposes Prometheus text format at `GET /metrics`. Metrics include:

```text
cyberfield_sandboxes{state}
cyberfield_initialization_duration_seconds
cyberfield_initialization_failures_total{class}
cyberfield_river_jobs{kind,state}
cyberfield_river_queue_oldest_seconds{kind}
cyberfield_terminal_snooze_oldest_seconds{kind}
cyberfield_http_requests_total{method,route,status}
cyberfield_http_request_duration_seconds{method,route}
```

Labels never contain Sandbox ID, Team ID, Assignment ID, digest, secret reference, token, URL path parameter value, or generated plaintext. Unknown error classes collapse to a bounded `other` value. Database-backed collectors use bounded queries and return scrape errors without blocking product APIs.

Prometheus is optional in Compose. The repository supplies scrape configuration and alert examples for queue age, terminal snooze age, initialization failure rate, quarantined Sandboxes, and scrape failure. Grafana is not included.

## 9. Competition Extension

Competition code lives under `extensions/competition` and depends on an application-facing Sandbox allocation port. `internal/core`, initialization, SecretStore, Ansible, and Sysbox adapters do not import the extension.

The model is:

```text
Team
  id, name, external_ref, created_at

Challenge
  id, name, revision_id, enabled, created_at

Assignment
  id, team_id, challenge_id, sandbox_id
  state: pending | provisioning | ready | failed
  created_at, updated_at
```

One Team has at most one Assignment for a Challenge. Assignment creation requests one Sandbox through the application port. Once recorded, `sandbox_id` is immutable. Assignment state is projected from the referenced Sandbox lifecycle. A failed Sandbox is retained for audit; the extension does not silently allocate a replacement.

Deleting or disabling a Team or Challenge does not delete a Sandbox. The extension exposes CRUD needed to create/list Teams and Challenges and to create/list/inspect Assignments. It does not expose submissions, judging, scoring, matches, or generated-value plaintext.

## 10. Persistence And Failure Semantics

Competition tables use a new forward-only migration and foreign keys to Scenario Revision and Sandbox records without changing core tables. Assignment creation persists the allocation request and resulting Sandbox identity with idempotency on `(team_id, challenge_id)`.

CyberField initialization keeps its existing durable semantics. Infrastructure failures retry without consuming the content mismatch budget. Digest mismatch reinitializes the same generation and value. Terminal finalization waits for PostgreSQL recovery and is surfaced by snooze-age metrics and alerts.

## 11. Security

- Tokens and master keys are environment or deployment secrets, never API payloads.
- Generated plaintext remains confined to SecretStore decryption and one Ansible run.
- Metrics and competition APIs expose no secret reference or plaintext.
- Deployment scripts reject unsafe paths and do not delete resources of unknown ownership.
- Privileged E2E uses randomized guest paths and bounded cleanup.
- Competition never accesses Sysbox directly.

## 12. Verification And Completion

Required automated gates are:

```text
go test ./...
go test -race ./...
go vet ./...
go build ./cmd/cyberfield ./cmd/cyberfieldd ./tools/guestexec-probe
python -m pytest packages/ansible-connection/tests -q
git diff --check
```

The real PostgreSQL/River integration and privileged Sysbox E2E execute without skip. Two retained Sandboxes are Ready. Two Teams, one Challenge, and two Assignments bind to the two distinct Sandboxes. Prometheus successfully scrapes `/metrics`, and the output passes a sensitive-label/value scan.

The final handoff reports service URLs, process or container state, Sandbox and Assignment IDs, data and log locations, exact unavailable external prerequisites if any, and safe stop commands.
