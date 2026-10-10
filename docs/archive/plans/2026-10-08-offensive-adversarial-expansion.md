# Offensive and Adversarial Expansion Implementation Plan

> **For agentic workers:** Use this plan task by task. Each workstream must remain on an independent branch/worktree and end with focused tests before integration.

**Goal:** Extend CyberField from its current offensive competition model to a fixed one-red/one-blue adversarial match while preserving the durable runtime, access isolation, observation and recovery guarantees already in production.

**Architecture:** Keep CyberField as a modular monolith. `offensive` continues to use the existing assignment and environment lifecycle. `adversarial` adds a match-owned shared environment, explicit red/blue participants, a separate blue management and observation path, and a platform-owned Judge service. Sysbox remains responsible for topology execution; CyberField owns match policy, authorization, phase transitions, checker results and scoring.

**Tech Stack:** Go core/app/adapter layers, PostgreSQL append-only migrations, existing HTTP/CSRF and scoped service identities, WireGuard/Sysbox access, observation archive, Prometheus/Loki and Python real E2E harness.

## Global constraints

- Supported match types in this phase are `offensive` and `adversarial`.
- Reserve `awd` for the later classic model with one environment per team; do not expose it in the create API yet.
- `adversarial` is fixed to one red participant, one blue participant and one shared environment.
- Do not introduce a generic capability DSL or arbitrary user-defined policy expressions.
- Existing offensive behavior and existing red-team access remain compatible.
- The shared environment belongs to the `Match`, never to either participant.
- During the adversarial active phase, automatic Apply/rebuild/reset must not overwrite participant changes.
- Only the platform/Judge may advance phases, reset, archive or destroy a shared environment.
- Red and blue credentials, management access, observations and artifacts are resource-scoped and time-bounded.
- Judge is a platform service identity, not a third participant or team session.
- Never expose Sysbox API, the host Docker socket, the platform database or other teams' credentials to a participant.
- Historical migrations remain append-only. Do not modify or delete existing runtime journals, observations or score events.
- Unknown provider effects remain blocked/manual recovery; do not add blind retries for non-idempotent actions.
- CI changes are outside this plan unless separately requested.

## Current baseline

The current system already provides:

- offensive assignment/environment lifecycle;
- durable Apply/Destroy operation journals and generation cleanup;
- single-controller and single-Sysbox-API coordination;
- WireGuard access profiles and scoped team sessions;
- observation references and durable topology archives;
- bounded runtime metrics and alert rules;
- Sysbox claim replay and agent command fencing;
- readonly runtime recovery diagnostics;
- isolated 10-team stability soak evidence.

Do not duplicate these facilities. The adversarial work should add match policy and participant boundaries above them.

## Workstream A: Freeze the current offensive contract

**Branch:** `chore/offensive-contract-baseline`

**Files:**

- `docs/operations/offensive-contract.md` (create)
- `docs/archive/acceptance/runtime-consolidation-acceptance.md`
- `docs/architecture.md`
- `tests/e2e/test_flow.py`, `tests/e2e/test_access.py`, `tests/e2e/test_recovery.py`

**Tasks:**

- Record that existing competitions map to `MatchTypeOffensive` semantically, even if no new database value is written yet.
- Document the current red access path, package lifecycle, reset behavior, archive cleanup and checker boundaries.
- Add a regression proving the current offensive flow does not require blue participants or match records.
- Record current image digests and recovery limitations without changing runtime behavior.

**Acceptance:** Existing offensive unit, database and real E2E suites pass; no schema change is needed for this workstream.

## Workstream B: Add match types and participant relations

**Branch:** `feat/match-types-and-participants`

**Files:**

- `internal/core/match/match.go` (create)
- `internal/core/match/match_test.go` (create)
- `internal/app/match/service.go` (create)
- `internal/app/match/ports.go` (create)
- `internal/adapter/postgres/match_store.go` (create)
- `migrations/009_match_participants.sql` (create; exact number must follow the current main)
- `internal/adapter/httpapi/match_handlers.go` (create)
- `api/*.yaml` and consumer contract tests

**Model:**

```go
type MatchType string

const (
    MatchTypeOffensive   MatchType = "offensive"
    MatchTypeAdversarial MatchType = "adversarial"
    MatchTypeAWD         MatchType = "awd" // reserved, not creatable
)

type MatchPhase string

const (
    PhaseSetup    MatchPhase = "setup"
    PhaseActive   MatchPhase = "active"
    PhaseFinished MatchPhase = "finished"
    PhaseArchived MatchPhase = "archived"
)

type ParticipantRole string

const (
    RoleRed  ParticipantRole = "red"
    RoleBlue ParticipantRole = "blue"
)
```

**Invariants:**

- `offensive`: one red participant and an environment owned by that competition path;
- `adversarial`: exactly one red, exactly one blue, one match-owned environment;
- `awd` is rejected by the create API with a clear “reserved” error;
- participant role is unique per match/team and cannot change after `active`;
- match type and environment binding cannot change after `active`;
- a participant cannot belong to two roles in one match;
- phase transitions are pure core decisions and persisted with events/CAS.

**Tests:** table-driven core transitions, duplicate participants, invalid type, setup-to-active guards, archive after finish, CAS loser without event, migration checksum and HTTP contract parity.

## Workstream C: Add blue management and observation access

**Branch:** `feat/adversarial-blue-access`

**Files:**

- `internal/core/match/access.go` (create)
- `internal/app/match/access_service.go` (create)
- `internal/app/authorization/match_policy.go` (create)
- `internal/adapter/postgres/match_access_store.go` (create)
- `internal/adapter/httpapi/match_access_handlers.go` (create)
- `migrations/010_match_access_grants.sql` (create)
- `deploy/compose.yaml` and service identity wiring
- `tests/e2e/test_adversarial_access.py` (create)

**Fixed policy:**

```text
offensive/red:
  business network and existing contestant package

adversarial/red:
  business network and attack evidence

adversarial/blue:
  management network
  scoped observation read
  explicitly allowlisted defense actions

judge/service:
  checker reads and judgement/score writes
```

Do not pass a generic permission list from the browser. Derive grants from match type, participant role, phase and environment ID. Grants have expiry/revocation and are invalidated at `finished`.

**Blue action boundary:** First release should support observation read, process/file/network inspection, configuration or code update in the scenario-owned paths, service restart and explicitly allowlisted defense actions. No host Docker socket, Sysbox API, platform SQL or arbitrary cross-environment access.

**Tests:** red cannot reach management endpoints; blue cannot access judge/platform endpoints; observation scope is match/environment bounded; revoked grants fail; one participant cannot read another match; offensive behavior remains unchanged.

## Workstream D: Make adversarial lifecycle environment-safe

**Branch:** `feat/adversarial-lifecycle`

**Files:**

- `internal/core/match/lifecycle.go` (create)
- `internal/app/match/lifecycle_service.go` (create)
- `internal/app/reconcile` targeted phase guard changes
- `internal/adapter/postgres/match_environment_store.go` (create)
- `migrations/011_match_environment.sql` (create if the relation is not covered by 009)
- `tests/e2e/test_adversarial_lifecycle.py` (create)

**Rules:**

- setup may Apply and verify the initial environment;
- active does not automatically rebuild or reset because a business service is unhealthy;
- active reconciliation may renew bounded infrastructure leases, observe resources and record unknown state;
- reset/archive/destroy require platform/Judge authority and explicit phase transition;
- red or blue disconnect only revokes that participant's grants;
- finished revokes both participants, then cleans every generation through the existing durable journal;
- cleanup failure retains ownership and blocks final archival confirmation.

Add a phase/ownership guard to the existing durable executor rather than creating a second adversarial executor. The existing journal key, generation and cleanup semantics remain authoritative.

**Tests:** blue modification survives normal reconciliation; red attack-induced service failure is not auto-rebuilt; participant exit does not destroy the environment; Judge archive revokes both grants and cleans all generations; failed cleanup remains visible and recoverable.

## Workstream E: Add the platform Judge

**Branch:** `feat/adversarial-judge`

**Files:**

- `internal/app/judge/service.go` (create)
- `internal/app/judge/ports.go` (create)
- `internal/core/judge/result.go` (create)
- `internal/adapter/postgres/judge_store.go` (create)
- `internal/adapter/httpapi/judge_handlers.go` (internal service boundary only)
- `migrations/012_judge_results.sql` (create)
- `deploy/compose.yaml` service identity configuration
- `tests/e2e/test_adversarial_judge.py` (create)

**Judge service permissions:** read the target environment and allowed observations; run checker binaries; write immutable judgement and score events; advance phase; trigger platform-controlled reset/archive/destroy. It never uses participant tokens and cannot mutate raw observation records.

**Result model:**

```text
judge_results
- id
- match_id
- environment_id
- round
- checker_name
- checker_revision
- result
- evidence_ref
- observed_at
- created_at
```

Use fixed checkers first: service availability, vulnerability state and defense-result verification. Do not introduce a score DSL in this phase. Every result includes ruleset/checker revision and environment generation.

## Workstream F: Real adversarial acceptance

**Branch:** `test/adversarial-acceptance`

**Files:**

- `tests/e2e/test_adversarial.py` (create)
- `tests/e2e/unit/test_adversarial.py` (create)
- `docs/operations/adversarial-acceptance.md` (create)
- `docs/operations/evidence/` sanitized result

**Scenario:**

1. Create one `adversarial` match.
2. Bind one red and one blue participant.
3. Prepare and open one shared environment.
4. Red uses the existing business access path.
5. Blue uses the management/observation path.
6. Red changes or attacks a controlled service.
7. Blue observes and applies a permitted defense action.
8. Judge runs availability/vulnerability/defense checkers.
9. Verify red cannot use blue management access, blue cannot use Judge/platform access, and neither can access another match.
10. Finish the match, revoke both grants, archive and verify all generations clean.
11. Restart Controller/API/agent at safe journal boundaries and verify the same operation identity.

**Pass conditions:** no automatic overwrite of blue changes during active; checker results are immutable and scoped; all grants expire; cleanup has zero residual topology/lease/package/subnet/journal ownership; no secrets appear in evidence.

## Workstream G: Source-side observation durability

**Branch:** `feat/tetragon-source-wal` (separate repository/provider integration if needed)

Do not add a second external live subscriber and call it source durability. The current evidence shows Tetragon v1.0 has bounded listener queues, no source cursor/ack/replay and can drop before CyberField first capture.

The next design must pin the Tetragon source revision and integrate an in-process filtered WAL before raw export:

- filter only verified CyberField topology ownership before writing payload;
- persist source epoch, monotonic segment sequence and stable event ID;
- publish committed batches with the existing manifest durability protocol;
- expose source capture health, quota and loss counters;
- make CyberField consume source WAL offsets with dedupe;
- preserve the explicit boundary that sensor downtime or listener overflow cannot be reconstructed;
- reject host/unowned/ambiguous events before disk persistence;
- add a reproducible pinned-image build and source protocol tests.

This work should begin only after the CyberField observation PR is stable. It may require a pinned Tetragon patch/release and should be reviewed as a provider-boundary change, not hidden inside the CyberField match PR.

## Workstream H: Read-only recovery diagnostics

**Branch:** `feat/runtime-recovery-diagnostics`

Add the readonly `scripts/runtime_recovery.py` tool and documentation:

- explicit project/env/Sysbox origin;
- repeatable-read PostgreSQL snapshot with bounded pages/time/output;
- exact run identity and cleanup inspection checks;
- interleaving re-read detection;
- safe classifications for uncertain admission, expired/unconfirmed, blocked and confirmed failure;
- private 0600 evidence output with no secrets or raw payloads;
- nonzero exit for unknown, malformed or changing evidence;
- no mutating API, SQL or provider operation.

## Release and merge order

1. Merge/publish current Sysbox fencing, CyberField observation and stability PRs after their final evidence is attached.
2. Merge source-side recovery diagnostics and run it readonly against the production instance.
3. Run source-side capture pressure on a private daemon; record actual rates, lag, source loss and drain time, not an invented SLO.
4. Implement and validate Tetragon source WAL before claiming end-to-end capture durability.
5. Implement match types and participants (`offensive`/`adversarial`) without changing offensive behavior.
6. Implement blue access and adversarial lifecycle guards.
7. Implement platform Judge/checkers.
8. Run the one-red/one-blue shared-environment E2E and publish the sanitized evidence.
9. Only then consider opening `awd` for the classic replicated-environment model.

## Explicit non-goals

- no arbitrary capability policy language;
- no multi-controller or multi-Sysbox-API execution;
- no transparent restart of arbitrary guest programs;
- no exactly-once provider effects claim;
- no automatic recovery that overwrites participant defense changes;
- no CI redesign in this phase;
- no production adversarial enablement before the dedicated E2E and source-WAL boundaries pass.
