# Runtime recovery diagnosis

`scripts/runtime_recovery.py` reads the selected instance's unfinished runtime
journal and verifies its recorded Sysbox receipts. It never submits Apply or
Destroy, retries a guest command, resets an assignment, deletes metadata, or
changes journal ownership. Run it on the Linux deployment host with Python 3.10+
and the existing Docker Compose installation.

```sh
python3 scripts/runtime_recovery.py \
  --project cyberfield \
  --env-file /absolute/path/to/instance.env \
  --sysbox-url http://127.0.0.1:39876 \
  --limit 10 \
  --evidence /absolute/private/directory/runtime-evidence.json
```

Select the actual agent-connected Sysbox endpoint for this instance. The project,
environment file and API origin are required; the CLI does not guess a running
instance. Instance selectors are checked by the shared configuration helper and
conflicting identities fail. Compose selects the project's `postgres` service;
the CyberField database/user are `cyberfield`, as in the supported Compose
configuration. No deployment secrets are printed. If Sysbox requires a bearer
token, pass `--sysbox-token-file /private/token`, never the token itself. HTTP
redirects and environment proxy routing are disabled.

Each page reports the total unresolved count and up to `--limit` operations
(default 10, maximum 100). When `has_more` is true, repeat with `--after` set to
`next_after`. Pagination is by stable operation ID. Each page is a separate
snapshot; ongoing reconciliation can change the total between pages. A page
selected with `--after` is always partial evidence, even if it is the last page.

Only IDs, generation/version, intent/status, deadline, receipt status and inventory
counts/booleans are retained. Raw provider errors, resources, inputs, private
payloads and tokens are excluded. The optional evidence file is newly created
with mode 0600; an existing path or symlink is refused. Store it in a private
directory. Its contents are the same allowlisted report printed to stdout.

The database transaction is repeatable-read and read-only with a five-second
statement timeout. Commands have a seven-second wall-clock budget; responses are
limited to 1 MiB. Every provider GET has a five-second total deadline, including
DNS, headers and body. The provider inspection loop has a 30-second budget;
remaining rows are explicitly unknown. A second bounded journal read detects
controller version/status changes. These reads are sequential, not an atomic
snapshot spanning PostgreSQL and Sysbox: even an unchanged journal does not prove
that the agent stopped executing.

Exit status 0 means a complete, successfully inspected current page starting at
the beginning; it does **not** mean every operation succeeded. Exit status 2 means
unknown evidence, a changing journal, partial pagination, invalid configuration,
or a failed evidence write. Missing records, HTTP 404, transport errors, unknown
statuses and malformed documents never count as empty resources or safe release.

| Classification | Safe next step |
|---|---|
| `uncertain_admission` | Restore the same controller and provider; allow original-key admission reconciliation. Do not invent a receipt or replacement operation. |
| `inputs_required` | Restore the fixed agent-connected API and controller; allow resupply of original inputs with the original key. |
| `blocked` | Human inspection of provider/agent health and retained resources. Preserve ownership; do not retry guest commands. |
| `expired_unconfirmed` | Inspect the original run. Deadline expiry alone proves neither execution failure nor release. |
| `confirmed_failed` | For Apply, inspect first, then use authenticated admin `POST /v1/assignments/{assignment_id}/reset` if a new attempt is intended. The API must enforce lifecycle guards and handoff; a conflict is not permission to edit SQL. For cleanup, restore provider health and let the controller reconcile the same operation. |
| `cleanup_confirmation` | Let the controller verify empty resources and no active operations before deleting metadata. This report never authorizes manual deletion. |
| `changed_during_inspection` / `unknown` | Repeat read-only diagnosis or investigate connectivity; do not mutate from incomplete evidence. |

Use the same compatible release with intact journal records and fewer workers
when reducing load during recovery. Never remove operation/migration rows to
permit an older binary. A failed or interrupted guest command must not be retried
just because it might be idempotent; establish side effects and use a new guarded
business intent when appropriate.
