# Reading observation pages

`GET /v1/assignments/{assignment_id}/observations/stream` returns the existing
Loki `status` and `data.result` envelope plus `pagination`. The gateway continues
to derive topology from the authorized assignment and checks authorization on
every request. It never accepts arbitrary LogQL or topology from a cursor.

Use `start` and `end` as Unix nanosecond strings for a half-open `[start,end)`
window (maximum 24 hours), `event_type` if desired, and `limit` from 1 to 200
(default 100). Defaults cover the preceding five minutes. Read
`pagination.has_more` even when a page is empty. If true, request the same path
with `cursor=pagination.next_cursor` and the same `event_type`, omitting
`start`, `end` and `limit`. Stop only when `has_more` is false.

Each normal page covers up to 60 seconds and at most 200 records. Overflow
returns complete earlier timestamp groups up to the next timestamp boundary.
When one timestamp alone exceeds a page, the gateway reads its complete group,
sorts by canonical stream labels and log text, and preserves repeated returned
occurrences. The continuation binds that group's SHA256 and stable occurrence
offset. Subsequent pages refetch and verify the group before using the offset;
changed content returns 409 and requires a fresh traversal. The client continues
using the opaque `next_cursor`; it must not construct or interpret offsets.

Normal upstream responses are bounded at 1 MiB. Exact timestamp reads are capped
at 4999 records and 16 MiB (a 5000th record proves the group is incomplete and
is rejected). Each client response remains at most 200 records and approximately
1 MiB. At most three Loki queries share a 15-second deadline after authorization.
Normal windows are half-open: their end is the next start. A partially consumed
group retains its timestamp; only a fully consumed group advances one nanosecond.
Thus a group larger than 200 records can be read completely across pages.

A single record that cannot fit the page, or a whole group beyond the explicit
4999-record/16-MiB safety budget, still returns 422 without silently advancing.
This endpoint remains bounded and is not an arbitrary-size export interface.

Cursors are signed and bind assignment, generation topology, filter, limit and
original end. They have no wall-clock expiry and become invalid after gateway
restart; restart the traversal on a cursor error. Reads are not a frozen Loki
snapshot: late arrivals require a fresh overlapping traversal. Client code must
handle 400/401/403/409/422/502 explicitly rather than displaying a failure as no logs.

## Verification

The original default Loki configuration reproduced the >4 MiB failure with
3,000 synthetic records and a five-second HTTP timeout. Explicit 32 MiB internal
send/receive budgets returned all 3,000 records (6.2 MB) in 0.156 seconds.
With pairs sharing timestamps, the real gateway handler against the same Loki
reconstructed all 3,000 unique records in 20 pages in 1.337 seconds, without
missing or duplicate sequence numbers. Each page stayed inside count/byte limits.
The gateway integration fixture substitutes authentication/assignment lookup;
it exercises the real paging handler and real Loki, not production login.

Run the disposable comparison and gateway test together:

```sh
python3 scripts/diagnostics/loki_message_probe.py \
  --output /tmp/loki-query-evidence.json --gateway-source "$PWD"
```

The probe uses only synthetic data, random loopback ports, labelled 2-CPU/1-GiB
containers and cleanup checks. Its output must be a new file. Evidence is in
`evidence/2026-10-08-loki-gateway-pagination.json`. This proves query delivery
and page reconstruction; it does not retroactively qualify the prior full
capture-pressure staircase or promise a production throughput SLO.

## Stable-position acceptance

The prior gateway returned 422 for 3,000 records at exactly the same nanosecond,
even with the Loki transport fix. The regression probe now supports
`--same-timestamp` (all 3,000 at one timestamp) and `--mixed-timestamps` (one
record before, 2,998 at the shared timestamp, and one afterward). These layouts
validate within-group continuation and advancement to subsequent timestamps.
The exact group is refetched for each page; this is bounded stateless verification,
not an unbounded snapshot cache. Completed earlier timestamps still have the
live-read late-arrival limitation described above.

Real Loki results for the stable-position revision:

- All 3,000 records at one nanosecond: 16 pages (15 data pages plus the final
  empty time-window page), 3.156 seconds, 3,000 unique sequence numbers.
- One earlier record, 2,998 shared-timestamp records, one later record: 17 pages,
  3.037 seconds, 3,000 unique sequence numbers.
- The previous gateway against the same fixed Loki returned 422.

See `evidence/2026-10-08-observation-stable-position.json`. These integration
fixtures substitute authentication and assignment lookup; authorization scope,
mutated groups, reordered streams and duplicate occurrences also have unit
coverage. Client code must follow continuation even for empty pages and stop
only when `has_more` is false.
