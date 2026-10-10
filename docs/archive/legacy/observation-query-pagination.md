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

Historical message-size and same-timestamp test results are retained in
[query evidence](../evidence/2026-10-08-loki-gateway-pagination.json)
and [stable-position evidence](../evidence/2026-10-08-observation-stable-position.json).
