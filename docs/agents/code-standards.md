---
title: 代码标准
description: 变更范围、红测试、Go/Python/TypeScript 规则、提交与 PR。
---

# Code standards

These standards apply to every change in this repository. The human entry
point is [CONTRIBUTING](../../CONTRIBUTING.md); this page is the detailed
version agents should follow.

## What a change contains

- One theme. Do not mix a behavior fix, an unrelated refactor and a formatting
  sweep in one PR.
- The behavior change and its tests. A bug fix starts with a test that fails
  for the reported reason before the fix.
- The owning guide, when a responsibility, interface, state transition,
  compatibility rule or failure behavior changes.
- Contract updates when an API changes: OpenAPI, consumer tests and, for
  persisted shape, an append-only migration. Never edit published SQL or its
  checksum.
- No new secret, credential, private path or production identifier in code,
  tests, logs, docs or artifacts.

## Tests

- Red first. Run the focused test and confirm it fails for the expected reason.
  A test that passes before the change does not prove the fix.
- Focused package first, then the affected suite. New concurrent code needs
  `go test -race`.
- Do not treat skipped, cancelled or unrun checks as passing. Say what ran and
  what did not.
- Unit tests must not depend on a real Docker/Sysbox/WireGuard stack. Real
  suites run serially on an identified idle host; see the
  [E2E map](../../tests/e2e/README.md).
- A regression from a real incident belongs in an existing suite and in
  [lessons](lessons.md); do not add a one-off script.

## Acceptance

For a behavior change, state:

- the invariant or contract restored;
- the failure mode before and after, including unknown outcomes and retries;
- the evidence: test name, real run, or both;
- compatibility limits and the rollback/upgrade path if state or protocol
  changed;
- what is intentionally out of scope.

## Go

- `internal/core`: pure decisions, no I/O, no database or HTTP imports.
- `internal/app`: use cases and narrow ports. No adapter imports, no database
  driver, no HTTP handler details.
- `internal/adapter`: HTTP, PostgreSQL and external protocols. Adapters own
  retries and error translation, not business policy.
- `cmd`: configuration and assembly only.
- Journal the business intent before external I/O. Unknown acceptance keeps the
  same key and payload; never retry with a new key. A release is proven by the
  worker's receipt and authoritative empty inventory, or by authoritative
  catalog absence.
- Persist and propagate the runtime's `error_class`; `error_code` is bounded
  diagnostic text and does not authorize an action.
- Use a transaction for state + event + bookkeeping. CAS losers append
  nothing. Never edit journal or migration rows to make an older binary work.
- Respect context cancellation and explicit deadlines; no unbounded provider
  calls inside a request path.
- Keep generated flags, team tokens and agent credentials out of logs and
  durable plaintext where the contract says digest-only.

## Python and E2E

- Suites live under `tests/e2e/cases/{single_host,multihost,private,external}`;
  shared fixtures and helpers live in `tests/e2e/support/`. Cases must not
  import each other; `unit/test_layout.py` guards this.
- A real suite only touches resources it created and labelled. Never aim a
  cleanup at an unidentified instance or production.
- Put an expensive/destructive suite in the correct environment group and
  document its prerequisites in the [E2E map](../../tests/e2e/README.md).
- Record evidence with the shared `Evidence`/assessment helpers; a failed
  assertion must not be hidden by teardown.
- Prefer deterministic drivers for wiring tests; model-driven dsh is for the
  acceptance suite.

## TypeScript and React

- Use the existing cookie/CSRF client and `useResource` identity boundaries.
- Render loading, empty and failed states separately; a stale response must not
  replace newly selected campaign/assignment data.
- Keep business logic out of router components and avoid duplicate feature
  requests.
- Use strict TypeScript, satisfy Hooks dependency checks, and fix stale
  dependencies instead of suppressing them.
- Use local primitives from `src/components/ui` and the theme in
  `src/styles/tokens.css`; do not introduce a sibling checkout dependency.
- Do not hide new routes behind nonliteral registration.

## Documentation

- One authoritative guide per topic. Link to it instead of copying.
- Describe the current branch, not a proposal. Planned work belongs in
  [ROADMAP](../project/roadmap.md); active work in [ongoing](../project/roadmap.md).
- Describe a PR's semantic change per affected subsystem; see the
  [agent docs](README.md) for the checklist.
- Update links and anchors; run `pnpm check:docs`.
- A production incident gets a record in [incidents](../project/incidents/README.md)
  and a reproducible regression; a recurring class gets a
  [lesson](lessons.md).

## Commits and PRs

- Commit messages explain the behavior, not the file list.
- A PR body states: problem, final behavior, validation, and material limits.
  Link the affected guide, tests and incident/lesson when relevant.
- Never bypass branch protection or required checks. Do not merge without the
  maintainer's explicit approval.
- Report failed, skipped or unrun checks plainly. Do not rewrite a historical
  result as a current one.
