# Immutable Apply recovery

Modern Apply uses a dedicated executor alongside the destroy executor. Each
step submits or observes at most one bounded request. The journal stores immutable
revision, absolute UTC deadline (microsecond canonical precision), input digest,
intent revision and provider receipt, never sensitive input plaintext. The trusted
input provider derives inputs from retained assignment generation/subnet and the
master key; a digest mismatch prevents submission. Unknown outcomes replay the
same key and exact payload. A terminal operation is never reissued.

Sysbox restart may lose sensitive in-memory inputs. `inputs_required` moves an
active operation to durable `resupply`; the next step replays original payload
and must receive the original receipt. This supports one Sysbox API endpoint;
multi-API routing without guaranteed hydration of the executing API is unsupported.

Verified failed/cancelled Apply retains topology ownership. A newer business
intent can atomically mark it handed_off and create cleanup. Rebuild additionally
requires an advanced generation. Network errors cannot hand off ownership. The
historical failure and its external reference remain in the journal.

Cleanup uses the authoritative cleanup-inspection endpoint. Complete array and
existence fields are required; active operations, backend errors or cached 404s
cannot establish absence. Legacy apply/destroy methods remain available and are
not silently used when modern protocol validation fails.

A keyed Apply conflict enters `blocked`, retaining topology ownership without
claiming terminal execution or retrying forever. Operator intervention is needed;
archive must not assume unknown external effects are absent. Suspension handoff
uses the retained `suspend_revision` even after rapid reactivation has advanced
the assignment's current business intent.

Modern startup must call `CheckRuntimeCapabilities` before workers or database
changes. It requires protocol `cyberfield-runtime-v1` and durable_apply,
keyed_destroy, cleanup_inspection, single_api_execution capabilities. A legacy
endpoint's 404, missing flags or unavailable response fails closed. Legacy mode
does not probe. Pin `SYSBOX_IMAGE` to a tested supporting image before enabling
modern mode; capability advertisement alone does not replace real deployment
E2E validation.

Apply schema changes ship in append-only migration 008. Migration 007 remains
byte-identical to the independent destroy-journal PR. Upgrade validation includes
a running pre-Apply destroy record and confirms its receipt/state survive.
