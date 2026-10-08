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

Each page covers up to 60 seconds, shrinking its window on excessive count or
bytes. The upstream response budget is 1 MiB; continuation metadata adds at most
4 KiB. At most eight Loki queries share a 15-second deadline after authorization.
A completed window's end becomes the next start: no nanosecond is skipped.
Equal timestamps are never split. An oversized single timestamp group or a
window too dense for the bounded query budget returns 422 with no continuation;
narrow the time range or event filter, or use an authorized archive export when
one timestamp is indivisible. This API does not promise arbitrary-size export.

Cursors are signed and bind assignment, generation topology, filter, limit and
original end. They have no wall-clock expiry and become invalid after gateway
restart; restart the traversal on a cursor error. Reads are not a frozen Loki
snapshot: late arrivals require a fresh overlapping traversal. Client code must
handle 400/401/403/422/502 explicitly rather than displaying a failure as no logs.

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
