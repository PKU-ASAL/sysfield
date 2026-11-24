# tests/e2e agent notes

Read the root [AGENTS.md](../../AGENTS.md), the [E2E map](README.md) and the
owning product guide first. This file adds local rules only.

## Layout

- `cases/single_host`: Docker/Sysbox/WireGuard on one host; some need root.
- `cases/multihost`: two Firecracker workers, each with a complete Sysbox; no
  root required.
- `cases/private`: explicit, serial, private-daemon suites (soak, pressure,
  prequeue, capacity, alerts).
- `cases/external`: preconfigured live endpoint or VM backend.
- `support/`: shared fixture/helper definitions. Cases must not import each
  other; `unit/test_layout.py` enforces this.
- `harness/`, `infrastructure/`, `suites/`, `fixtures/`, `env/`: protocol,
  worker provider, assessors and data. Do not put a case's private fixture in
  `support/`.

## Safety

- Only touch resources the suite created and labelled. Never clean up an
  unidentified instance, a production deployment or another project's Compose
  stack.
- Real data planes run serially on an idle, isolated host with a verified
  `SYSBOX_IMAGE`; worker labs also need a verified kernel/rootfs and the
  operator's bridge/TAP.
- Do not run two real-stack suites at once. `docker kill` is a manual stop;
  emulating a crash needs a host-side signal.
- Keep team tokens, agent tokens, WireGuard keys, flags and private paths out
  of logs, evidence and reports.
- Mounted `deploy/config` must be readable by its container users; the stack
  preflight fails before compose if not.
- Guest temporary paths must be unique per team and, for `wg-quick`,
  a valid interface name (`wg00.conf`, not a long hyphenated name).

## Evidence and cleanup

- Record what the run observed with the shared evidence/assessment helpers;
  assertion failures must not be hidden by teardown.
- Capture diagnostics before stopping a failed stack. Use `E2E_KEEP_STACK=1`
  only for debugging and state that it is not an acceptance result.
- A skipped, cancelled or interrupted suite is not a pass. Report what ran.

## Adding a suite

1. Pick the environment group; name the file after the behavior.
2. Use `support/` for shared fixtures; do not import another case.
3. Add a Makefile target, a row in [README.md](README.md), and (if it comes
   from an incident) a record in [docs/incidents](../../docs/project/incidents/README.md)
   plus a [lesson](../../docs/agents/lessons.md).
4. Assert platform state (apply status, diagnosis, generation, error code) and
   worker/ownership evidence, not only an HTTP status.
5. Distinguish "waiting/retrying" from "failed"; never turn a retryable
   condition into a rebuild in the assertion.

## Common commands

```sh
make e2e-platform-lifecycle          # single-host quick lifecycle check
make e2e-multihost-lifecycle         # multi-worker reference lifecycle
make e2e-multihost-deploy            # dsh acceptance (needs model credentials)
make e2e-worker-admission            # capacity refusal + archive cleanup
python3 -m pytest tests/e2e/unit tests/python -q
```
