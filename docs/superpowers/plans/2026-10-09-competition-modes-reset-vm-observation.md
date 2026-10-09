# Competition modes, cross-team reset and VM observation implementation plan

> **For agentic workers:** implement task-by-task with independent branches/worktrees. Every task requires focused tests before merge and preserves the existing single-writer archive and durable runtime journal.

**Goal:** Evolve CyberField from team-owned assignments into explicit offensive/adversarial matches with red/blue seats, correct cross-team scoring, safe reset/history behavior, and a verified one-VM SysArmor observation path.

**Architecture:** Campaign owns frozen mode and rules. Match owns a red seat, an optional read-only blue seat in offensive mode, a required blue seat in adversarial mode, and one shared Assignment. RuntimeGeneration remains an assignment concern. Observation sources (Tetragon or SysArmor) submit to one canonical archive commit boundary; query/export authorization selects Match, seat and generation.

**Tech Stack:** Go modular monolith, PostgreSQL append-only migrations, existing authorization and coordination ports, gateway/OpenAPI, React/Vite, Sysbox/Firecracker, SysArmor DataBatch/DataAck.

## Global Constraints

- Keep `internal/core` pure and `internal/app` adapter-free.
- Do not put red-team authorization behind `EnvironmentRead`.
- Do not include runtime generation in the stable score-award uniqueness key.
- Reset never clears awards, extends campaign time or deletes committed evidence.
- A complete export checkpoint confirms one chunk; `complete=true` confirms the snapshot.
- Only one canonical archive writer exists; VM ingestion must use that commit interface.
- Unknown VM/identity/telemetry status is not treated as zero events.
- Migrations are append-only; no production or active-QEMU destructive tests.

## Review baseline and risks

The current code derives assignments from `(campaign, team, scenario revision)` and stores `assignments.team_id`; HTTP authorization and flag scoring assume that team owns the environment. `score_awards` is unique on `(assignment_id, scoring_key)` and the award recipient is read from `assignments.team_id`. Reset advances generation, revokes access before the CAS, and has no durable reset-request/audit entity. Historical observation references exist, but stream/export derive only the current generation. The current Docker source is verified and published; actual L3 VM SysArmor installation and enrollment remain unverified.

The migration risk is high in authorization and scoring: relaxing same-team checks without moving award ownership permits wrong-team awards and leaked telemetry. Resource reset and observation retention must be coordinated by stable Match/Assignment identity plus generation selection. Any VM implementation that trusts guest topology labels or opens a second archive writer violates current boundaries.

### Task 1: Freeze domain vocabulary and compatibility mapping

**Files:**
- Create: `docs/design/2026-10-09-competition-modes-and-observation.md` (already drafted; update only through review)
- Create: `docs/operations/evidence/2026-10-09-model-baseline.json`
- Test: `internal/core/campaign/*_test.go`

- [ ] Record `offensive`, `adversarial`, `match`, `match_seat`, `assignment`, `generation`, `objective`, `flag_instance`, `reset_request`, `writeup` definitions.
- [ ] Map every existing campaign/team/assignment to an offensive Match with one red seat; do not alter IDs or awards.
- [ ] Add pure validation tests: adversarial requires exactly one red and one blue seat; offensive permits zero or one blue read-only seat; seat teams differ; committed mode/seat changes are rejected.
- [ ] Commit only documentation and pure core compatibility helpers.

### Task 2: Add Match and seat persistence

**Files:**
- Create: append-only `migrations/009_matches_seats.sql`
- Modify: `internal/core/campaign/` models and invariants
- Modify: `internal/app/buildcampaign/` ports and assembly
- Modify: `internal/adapter/postgres/` repositories and integration fixtures
- Test: disposable PostgreSQL migration, uniqueness and concurrent seat assignment tests

- [ ] Add match mode, campaign/match relation, one assignment per match, red/blue seat role, seat status and immutable committed fields.
- [ ] Add foreign keys to campaign participation/team membership and unique constraints for one role per match and one seat per team per match.
- [ ] Backfill existing assignments/memberships as offensive matches with red seats inside a migration transaction; preserve assignment IDs, generations, canaries and scores.
- [ ] Lock campaign→match→seat→assignment in writes; add CAS tests for concurrent pairing and committed mode changes.

### Task 3: Introduce cross-team attack authorization

**Files:**
- Modify: `internal/core/identity`, `internal/app/authorization`
- Create: `internal/app/matchaccess/` ports and service
- Modify: `internal/adapter/postgres/api_credentials.go`, access/lease stores and HTTP gateway
- Modify: `api/cyberfield.v1.yaml`
- Test: cross-team auth, token bounds, route contract and DB integration tests

- [ ] Add explicit `attack:access`, `observations:read`, `observations:history:read`, `observations:export`, `environment:defend`, `environment:reset:request` policies.
- [ ] Issue attack credentials bound to red seat + target match/assignment/generation; never give red `EnvironmentRead`.
- [ ] Issue blue read credentials bound to blue seat + match and authorized generations; keep management credentials separate.
- [ ] Reject cross-match, wrong-seat, old-generation and revoked-grant access at every page/chunk/lease continuation.

### Task 4: Move scoring ownership to the red seat

**Files:**
- Create: append-only `migrations/010_match_scoring_awards.sql`
- Modify: `internal/core/scoring`, `internal/app/scoring`, `internal/adapter/postgres/scoring_store.go`
- Modify: API schemas and contestant clients
- Test: DB integration and race tests

- [ ] Add stable objective/flag-instance references and award recipient red seat/team.
- [ ] Preserve current dynamic flag behavior: derive from assignment and flag key, inject at Apply; generation does not open a new score opportunity.
- [ ] Enforce unique `(campaign, match, red_seat, target_assignment, objective)` (or equivalent immutable objective key), not generation.
- [ ] Return `score_delta=0` for duplicate awards while exposing prior awarded score separately.
- [ ] Test red-vs-blue submission, wrong target, two red teams, duplicate concurrent submit, reset/submit interleavings and campaign close.

### Task 5: Durable reset request and policy

**Files:**
- Create: append-only `migrations/011_reset_requests.sql`
- Modify: `internal/app/reset`, coordination and runtime journal ports
- Modify: `internal/adapter/postgres/assignment_store.go`, reset HTTP API and UI
- Test: DB concurrency and interruption/recovery tests

- [ ] Persist request ID, idempotency key, match/assignment, requester seat, reason, approval, state, old/new generation and failure.
- [ ] Add offensive self-reset policy (configured cooldown/limit) and adversarial request+approval policy; no silent default unlimited reset.
- [ ] Persist pending fence before revocation/cleanup so reconciliation cannot recreate the old desired generation.
- [ ] Revoke red and blue old-generation access where applicable, preserve awards/evidence/SLA timestamps, complete durable cleanup, create new generation/source identities and reissue only allowed credentials.
- [ ] Test duplicate requests, concurrent red/blue requests, failure after revocation, restart at every step, old token/package rejection, no cross-match impact and no score changes.

### Task 6: Historical generation directory and blue read/writeup

**Files:**
- Create: append-only generation history/reference projection and writeup metadata migration
- Modify: gateway stream/export, observation reference repository, OpenAPI and UI
- Create: blue writeup upload/list/download application service and bounded private storage adapter
- Test: generation scope, export cursor, red denial, reset history and private file handling

- [ ] Add trusted generation listing with start/end/reset reason/source coverage/gaps.
- [ ] Pin generation in stream/export cursors; support blue history permissions and reject red/unknown/future generations.
- [ ] Store blue writeups by match/blue seat with bounded size, private access, version and timestamp; do not parse or score content in this phase.
- [ ] Test G0/G1 separation, late G0 events, reset cursor rejection, writeup persistence and cross-match denial.

### Task 7: Verify one VM SysArmor source

**Files:**
- Create: `docs/operations/evidence/2026-10-09-vm-sysarmor-audit.json`
- Modify only after audit: `deploy/vm/`, scenario artifact manifests and source contracts
- Test: isolated new VM only; never inspect or modify active user QEMU disks

- [ ] Identify actual kernel/rootfs hashes and confirm SysArmor install path, version, service, sensor capability, local spool and event sequence.
- [ ] Confirm standalone versus managed export configuration; do not treat `watch/get` as durable catch-up.
- [ ] Verify one controlled exec/exit/connect event locally and record resource overhead and failure boundaries.
- [ ] Keep this task read-only until evidence proves the selected image/runtime is the intended L3 artifact.

### Task 8: Add authenticated SysArmor DataPlane receiver

**Files:**
- Create: narrow `internal/app/observationreceive/` port/service and `internal/adapter/sysarmor/` receiver
- Modify: one canonical archive writer boundary and source registry
- Modify: `api` only for source/generation health if needed
- Test: DataBatch/DataAck integration with disposable receiver and archive writer

- [ ] Bind enrollment epoch, agent/host/VM identity, match/assignment/generation/node; reject guest topology claims.
- [ ] ACK only after canonical archive commit; persist batch/sequence deduplication and retryable/duplicate responses.
- [ ] Test ACK loss, receiver restart, duplicate batches, partial batch rejection, spool replay, clone identity rejection and guest disconnect.
- [ ] Feed existing blue query/export paths; do not create a VM archive or second writer.

### Task 9: Migration, release and multi-node L3 acceptance

**Files:**
- Create: append-only migration checksums/evidence and release manifest update
- Modify: deployment/compose only after Tasks 1–8 pass
- Test: one VM then multi-node L3 isolated E2E, reset/history/blue permissions

- [ ] Migrate old offensive records and score totals; verify counts and foreign keys in disposable PostgreSQL.
- [ ] Build/publish exact backend/web/sensor/VM artifacts by digest; backup before switch.
- [ ] Run red/blue match matrix, reset interruptions, G0/G1 history, writeup, VM reconnect and archive cleanup.
- [ ] Publish limits: guest compromise truth boundary, precommit loss, source outage gaps, retention and capacity.

## Review and completion gates

No implementation task begins until Task 1 vocabulary and the three product choices are approved: offensive blue optional/read-only, adversarial one red plus one blue/shared match, and dynamic flag policy (assignment-stable current behavior versus explicit generation rotation).

Every migration task has a reversible isolated restore drill. Every HTTP change updates OpenAPI and bidirectional route tests. Every concurrency change runs focused tests then `go test -race`; every source/VM change uses private labeled stacks. CI remains outside this plan unless explicitly added later.
