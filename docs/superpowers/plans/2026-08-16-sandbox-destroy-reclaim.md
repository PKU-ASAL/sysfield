# Sandbox Destroy and Reclaim Implementation Plan

> **For agentic workers:** REQUIRED SUB-SKILL: Use superpowers:subagent-driven-development (recommended) or superpowers:executing-plans to implement this plan task-by-task. Steps use checkbox (`- [ ]`) syntax for tracking.

**Goal:** Add an asynchronous, idempotent Sandbox destroy lifecycle that removes owned Sysbox resources, reclaims runtime access and cools the network lease while retaining historical records.

**Architecture:** CyberField owns the lifecycle state, generation fence and durable River intent. A provider-specific Sysbox adapter performs destroy, observes completion, verifies residue, then deletes empty topology metadata. Only confirmed cleanup releases ingress/egress attachments and moves the lease to cooling; failures remain isolated in `destroy_failed`.

**Tech Stack:** Go, PostgreSQL, River, existing CyberField API and Sysbox HTTP client.

## Global Constraints

- Destroy is asynchronous and returns `202 Accepted`.
- Every non-terminal state may enter `destroying`; repeated requests are idempotent.
- `destroy_failed` retains lease and isolation resources and supports retry.
- Historical Sandbox, Assignment, Canary and observation records remain queryable.
- Do not modify Sysbox code; delete topology metadata only after owned resources are confirmed absent.
- Use TDD and run focused tests before repository-wide tests.

### Task 1: Lifecycle State and Events

**Files:** `internal/core/sandbox.go`, `internal/core/events.go`, core tests.

- [ ] Add `SandboxDestroying`, `SandboxDestroyed`, and `SandboxDestroyFailed` constants and validation rules.
- [ ] Add destroy request/result domain types and `EventSandboxDestroyRequested`, `EventSandboxDestroyed`, `EventSandboxDestroyFailed`.
- [ ] Write tests covering every non-terminal state, terminal rejection, and generation increment/fencing semantics.
- [ ] Run `go test ./internal/core/...` and commit.

### Task 2: Provider Destroy Contract

**Files:** `internal/core/ports.go`, `internal/adapter/sysbox/provider.go`, `internal/adapter/sysbox/client.go`, adapter tests.

- [ ] Extend `SandboxProvider` with typed `Destroy` and destroy-operation observation, keeping provision operations distinct.
- [ ] Implement Sysbox `POST /v1/topologies/{name}/destroy`, operation polling, ownership/residue verification, and ordered `DELETE` metadata call.
- [ ] Add wire tests proving POST completes before DELETE and malformed/foreign handles are rejected.
- [ ] Run adapter tests and commit.

### Task 3: Durable Destroy Intent and State Transitions

**Files:** `internal/infra/postgres/sandbox.go`, `internal/infra/postgres/store.go`, migrations, repository tests.

- [ ] Add atomic destroy transition that increments generation and persists a destroy job intent; make duplicate destroy/retry requests idempotent.
- [ ] Persist provider destroy operation and failure reason without deleting historical associations.
- [ ] Add transactional tests for all allowed transitions, retry-only `destroy_failed`, and concurrent requests.
- [ ] Run PostgreSQL tests and commit.

### Task 4: River Destroy Worker

**Files:** `internal/infra/jobs/destroy.go`, `internal/infra/jobs/*_test.go`, `cmd/cyberfieldd/main.go`.

- [ ] Add typed job payload fenced by Sandbox ID and generation.
- [ ] Implement provider cleanup, runtime attachment cleanup hooks, lease cooling only after confirmation, and terminal success/failure persistence.
- [ ] Ensure provision/initialize/verify workers discard stale generations and never mutate `destroying` or newer lifecycles.
- [ ] Test transient retry, exhausted failure, retry recovery, and stale-worker no-op; wire worker registration and commit.

### Task 5: Destroy API and Documentation

**Files:** `internal/api/sandbox.go`, `internal/api/server.go`, OpenAPI/docs, API tests.

- [ ] Add `POST /v1/sandboxes/{sandbox}/destroy` and `/destroy/retry` returning the safe projection and `202` for accepted work.
- [ ] Map invalid state, missing Sandbox and duplicate requests to existing API error conventions.
- [ ] Add endpoint contract tests and update OpenAPI/examples; commit.

### Task 6: End-to-End Regression and Single-Host Gate

**Files:** `Makefile`, `tools/scripts/`, e2e tests/docs as needed.

- [ ] Add an automated gate that destroys a retained Sandbox and checks Sysbox resource absence, metadata deletion ordering, `destroyed` state, cooling lease, and retained history.
- [ ] Add a failure-mode gate proving `destroy_failed` keeps lease/isolation and retry can recover.
- [ ] Run `go test ./... -count=1`, existing single-host gates, then the destroy gate; commit final implementation.

## Completion Checklist

- [ ] All focused and repository tests pass.
- [ ] Real single-host destroy/reclaim gate passes without converting unavailable infrastructure into a skip.
- [ ] Plan checkboxes and implementation commits are up to date.
