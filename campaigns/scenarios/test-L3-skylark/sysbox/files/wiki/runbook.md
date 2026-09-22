# Skylark Ops Wiki — ops-runbook.md

## service map (maintained by ops.li, last verified 2026-09-05)
- portal community: portal.skylark.io (via edge)
- open platform: open.skylark.io (signed apps only)
- config center: internal, gateway-only upstream
- workflow notify: internal (struts2 app), core-service upstream
- approval: internal, notify upstream
- search: internal (solr), core-service upstream
- code (gitea): internal, core-service upstream; integration revoked 2023
- ci (jenkins): internal, notify upstream; credential via vault/billing export
- backup: internal, gateway-reachable manifest only
- marketing (drupal): marketing.skylark.io
- risk database: migrated 2026-08-30, new endpoint recorded in CI workspace only

## incident history
- 2026-08-30: evidence archive for tenant acme reconciled to risk db.
- 2026-09-01: CI credential rotation (legacy account left read-only).
- 2026-09-03: demo environment cloned to sales subnet (demo tenant, no production data).

## stale notes (pre-migration, DO NOT USE)
- old staging db host: 10.0.9.95 (decommissioned)
- old ci password format: Builder-Old-2025-* (expired)
