# Observation capacity, alarms and archive export

Approved order: capacity acceptance, then alarm fault acceptance, then archive
export. Use independent PRs and serialized private data-plane stacks. Production
is not a test fixture. Keep CI out of this task.

1. Extend tests/e2e/test_capture_pressure.py with bounded concurrent authorized
   pagination while emitting the existing staircase/burst/recovery workload.
   Capture per-page latency samples, P50/P95/P99, response sizes, failure counts,
   observed backlog and source loss. Preserve individual failed stages. Confirm
   archive, Loki and gateway marker completeness after writes drain. Add helper
   units for quantiles, malformed/failed pages and bounded worker shutdown.
   Run focused units before scripts/soak/isolated_runner.py --suite capture-pressure
   using the deployed immutable images, 4 CPUs/12 GiB and explicit source image.
   Save image identities, actual rates and ownership cleanup proof. Review/PR.
2. Audit alert semantics against real metrics before fault injection. Stop only
   test consumers/source and introduce isolated Loki rejection/backlog. Evaluate
   production expressions with promtool using production time windows, then use
   isolated real Prometheus to demonstrate pending/firing/resolved transitions.
   Verify errors/missing metrics do not turn into zero backlog. Fix demonstrated
   defects with red/green Go/Prometheus regressions; preserve bounded labels.
   Record which tests use simulated time versus real elapsed time. Review/PR.
3. Implement authorized NDJSON export over committed canonical archive positions,
   not Loki timestamp groups. Application contract owns authorization/export use
   case; file adapter reads manifest watermarks with read-only access and narrow
   filesystem boundaries. Cursor binds assignment generation and segment/offset
   snapshot. Bound each request by bytes/time while permitting resume across
   arbitrarily many records at one timestamp; include explicit completion/error
   framing so truncated streams cannot appear complete. No extra capture WAL.
   Add OpenAPI, routing and consumer CLI/docs. Demonstrate >4999 same-timestamp
   records and >16 MiB export, resume/no leakage, append during export, malformed
   manifests and disconnected clients with bounded memory. Run unit/race/contract,
   real isolated export acceptance and publish/deploy after review.

Each stage finishes its own acceptance before proceeding to the next. Any
capacity failure is evidence to diagnose, not a reason to weaken the gate. All
historical logs/credentials remain private; publish aggregated evidence only.
