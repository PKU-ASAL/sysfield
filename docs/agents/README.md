---
title: 代理文档
description: 编码代理的文档分工、评审清单与更新规则。
---

# Agent documentation

This directory is the agent-facing layer over the project guides. It does not
replace them: product behavior lives in the owning guide, source lives in the
packages those guides link, and this layer says where to look, how to change it
and how to review it.

| Page | Purpose |
| --- | --- |
| [Subsystems](subsystems.md) | Subsystem → owning guide → source → tests; update it when those move |
| [Code standards](code-standards.md) | What a change contains, tests, Go/Python/TypeScript rules, docs, commits |
| [Lessons](lessons.md) | Rules extracted from merged bugs and production incidents |

The root [AGENTS.md](../../AGENTS.md) is the only entry point. Scoped files add
local navigation only: [services/match](../../services/match/AGENTS.md) and
[tests/e2e](../../tests/e2e/AGENTS.md).

## Maintain this layer

- Keep one fact in one place. Link to the owning guide or source symbol instead
  of copying implementation that changes.
- Update [subsystems.md](subsystems.md) when a responsibility, interface,
  state transition, compatibility rule, failure behavior, source directory or
  test entry changes.
- Add a [lesson](lessons.md) when an incident or merged bug reveals a rule that
  would have caught it, and link the owning test or incident record.
- Do not put a product contract here. If a reader needs the contract, the page
  must link to it.
- Update the root AGENTS high-risk table when a recurring mistake becomes a
  review rule.

## Describe a PR's semantic change

For each affected subsystem, state:

- the trigger and the runtime path that changes;
- the before and after behavior, including failure and compatibility behavior;
- the interface, state or migration changes;
- the owning guide updated in the PR;
- the test or runtime evidence that exercises the claimed behavior;
- what was not run and why.

A refactor that preserves the documented contract should say so explicitly.
This is an author-provided explanation for a reviewer to verify against the
diff and surrounding code; it is not a conformance proof.

## Review a change

1. Identify the affected subsystem and trace the real runtime path, including
   callers and state transitions beyond the changed lines.
2. Compare the claimed before/after behavior with the base and head.
3. Check that changed contracts appear in the owning guide and that source
   links still resolve.
4. Check that cited tests or runtime evidence actually exercise the behavior;
   report skipped, flaky or unrun checks.
5. Look for the failure class, not only the reported sample: unknown outcomes,
   retries with new keys, release without evidence, placement changes,
   plaintext secrets, audit/award split transactions.
6. A documentation-only change does not prove an implementation change.
