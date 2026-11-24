---
title: 子系统地图
description: 责任到权威指南、源码与测试的对照。
---

# Subsystem map

Find the row for the behavior you are changing, read the owning guide, then
open the source and tests it names. A subsystem may span packages; the guide
describes the behavior those packages provide together.

| Subsystem | Responsibility | Owning guide | Source | Tests |
| --- | --- | --- | --- | --- |
| Campaign lifecycle and enrollment | Campaign states, freezing, team registration, Match/Assignment creation, scenario roster changes, archive | [competition](../concepts/competition-model.md) | `internal/core/campaign`, `internal/app/buildcampaign`, `internal/app/enrollment`, `internal/app/lifecycle`, `internal/app/matches`, `internal/adapter/postgres` | `make e2e-flow`, `e2e-closed-loop`, `e2e-platform-lifecycle`, `office-intranet*` |
| Assignment runtime and journal | Durable Apply/rebuild/release/suspend, retries, readiness, reset execution, cleanup evidence | [architecture](../concepts/architecture.md), [boundaries](../concepts/boundaries.md), [distributed-runtime](../concepts/workers-and-placement.md) | `internal/app/reconcile`, `internal/app/reset`, `internal/app/environmentcontrol`, `internal/adapter/sysbox`, `internal/adapter/postgres` | `e2e-multihost`, `e2e-multihost-failures`, `e2e-multihost-lifecycle`, `e2e-worker-admission`, `e2e-failure-recovery` |
| Placement and worker registry | Which worker holds a topology, worker probes, capacity admission feedback, subnet inventory inputs | [distributed-runtime](../concepts/workers-and-placement.md) | `internal/core/placement`, `internal/app/placement`, `internal/adapter/sysbox/fleet.go`, `internal/adapter/subnetinventory` | `e2e-multihost`, `e2e-worker-admission`, placement unit tests |
| Access and WireGuard | Attack access, leases, package delivery, peer revocation, gateway routing | [competition](../concepts/competition-model.md), [architecture](../concepts/architecture.md) | `internal/app/access`, `internal/adapter/wireguard`, `cmd/sysfield-access`, `cmd/sysfield-gateway` | `e2e-access`, `e2e-boundaries`, `e2e-multihost-lifecycle` |
| Observation archive and export | Canonical archive, authorization, committed prefixes, online view, forensic export, restore | [observation](../concepts/observation.md) | `internal/app/observationarchive`, `internal/app/observationexport`, `internal/adapter/observation*`, `internal/adapter/observationsource`, `integrations/tetragon`, `cmd/sysfield-observation-*` | `e2e-observability`, `e2e-observation-export`, `e2e-recovery`, export unit tests |
| Scoring, audit and boards | Submission admission, audit, awards, team progress, A/B boards, policy freezing | [scoring-and-audit](../concepts/scoring-and-audit.md) | `internal/core/scoring`, `internal/core/adjustedscoring`, `internal/app/scoring`, `internal/app/adjustedscoring`, `internal/app/submissionquery`, `internal/app/teamprogress`, `internal/adapter/postgres` | `e2e-closed-loop`, `make test-db` B-score HTTP test, `office-intranet*` |
| Blue-team penalty pipeline | Observation export → detection service → alert store → `detection_bscore` (v2 policy) → `POST /v1/scoring-adjustments`; deterministic request IDs, sealed/pending source states; the earlier per-team ledger chain was removed, no compatibility kept | [blue-team contract](../reference/blue-team-penalty-contract.md) | `services/detection`, `deploy/detector`, `scripts/blue_team`, `internal/app/adjustedscoring`, `internal/adapter/postgres/bscore*` | `services/detection/tests`, `tests/python/test_detection_bscore.py`, `test_penalty_doc_matches_policy.py`, `tests/python/test_detection_policy.py`, `e2e-multihost-detection` |
| Accounts and authentication | Local passwords, OIDC/UAAA, browser sessions, team tokens, invitations, admin credentials | [competition](../concepts/competition-model.md), [deployment](../guides/deploy.md) | `internal/core/identity`, `internal/app/browserauth`, `internal/app/credentials`, `internal/app/admins`, `internal/adapter/authentication`, `internal/adapter/uaaa` | `e2e-flow`, auth unit/contract tests |
| Scenario authoring and import | Bundle validation, revisions, visibility policy, preflight, release rules | [scenarios](../guides/scenarios.md), [competition](../concepts/competition-model.md) | `internal/core/scenario`, `internal/app/publish`, `internal/app/scenariorelease`, `scripts/scenario*`, `campaigns/scenarios`, [campaigns/README](../../campaigns/README.md) | `office-intranet*`, `e2e-scenario-release`, scenario script tests |
| Frontend | Competition UI, auth gates, feature requests, local primitives and theme | [frontend](../development/frontend.md) | `apps/match/src` | `pnpm --filter @sysfield/match test:browser` |
| CI workflows and runners | Event triggers, job routing, verification evidence and runner operation | [CI](../../tests/ci/README.md), [testing](../../tests/README.md) | `.gitea/workflows`, `Makefile` | `pnpm check:docs`; runner smoke and server-dispatched workflow evidence |
| Deployment and worker stack | Compose assets, worker bootstrap, gateway/observation links, env configuration | [deployment](../guides/deploy.md), [distributed-runtime](../concepts/workers-and-placement.md) | `deploy/`, `scripts/worker_*`, `scripts/compose.py`, `services/match/cmd` | `e2e-multihost`, `tests/python/test_worker_*`, deployment script tests |

## Maintaining the map

Independent streaming detection is owned by [detection](../concepts/detection.md), with code
in `services/detection` and deployment in `deploy/detector`. Its scoring bridge is
`scripts/blue_team/detection_bscore.py`; full acceptance is `e2e-multihost-detection`.


- Add a row for a new subsystem only when it owns a contract or a runtime path
  that another change can break.
- Update the row when a source directory, test entry or owning guide changes.
- Keep each fact in the owning guide; this table only routes.
- If a change crosses rows, say so in the PR and update every affected guide.
