# Bounded Loki query delivery

The retained `verified-pressure-data` and `final-pressure-data` Loki logs show
`ResourceExhausted: grpc: received message larger than max` at the internal
querier-to-frontend result delivery. Responses grew from 4,465,064 to 6,450,658
bytes against a 4,194,304-byte server receive limit. The matching queries took
roughly 17–25 ms to execute; the frontend never received their results and the
HTTP client timed out. Increasing CPU or the HTTP timeout does not address this
failure. Earlier ingestion 429 responses are a separate write-side limit.

The approved fix has two layers:

1. Configure the pinned Loki server's send and receive budgets to 32 MiB. Keep
   the limit finite and verify the exact flags against Loki 3.3.2. A disposable
   Loki comparison uses 3,000 synthetic records exceeding 4 MiB, the same query
   and the same five-second client timeout before and after the configuration.
2. Bound the authorized gateway query by time, count, encoded response bytes
   and request deadline. Return continuation metadata with the existing Loki
   streams response. Every page reauthorizes the assignment and binds its cursor
   to the derived topology and filter. Preserve timestamp ties rather than
   advancing past an incompletely read timestamp. An indivisible timestamp
   group that exceeds the budget must fail explicitly, never silently truncate.

Use independent changes for deployment transport configuration and application
pagination. Test malformed and oversized upstream replies, invalid cursor
scope, equal timestamps, expiry and restart, and full multi-page reconstruction.
The archive remains the source of durable records. Pagination is not a snapshot
of late-arriving ingestion; callers may re-query overlapping historical windows.
These changes do not expand capture scope or alter Sysbox resource execution.

## Transport comparison result

The isolated comparison completed with the same pinned Loki image ID:
- Default 4 MiB: five-second timeout, five server message-size errors, no OOM.
- Explicit 32 MiB: all 3,000 unique records returned, 6,200,102 response bytes,
  0.190 seconds, no message-size errors and no OOM.

See `docs/operations/evidence/2026-10-08-loki-message-regression.json`.
This demonstrates the transport fix without increasing CPU or timeout. It is
not a substitute for workload-wide capture capacity or API pagination acceptance.
