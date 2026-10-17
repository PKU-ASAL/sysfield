# Verified compressed observation reads

Create one maintenance-side resolver for raw versus published local zstd frames. Optional configuration prefers a compressed representation only when a canonical seal and published compression index exist. Reject malformed/corrupt published representations instead of silently falling back. Preserve manifest bytes, IDs, logical offsets and original authorization boundaries.

Integrate NDJSON export, archived ZIP reconstruction, Loki byte replay and process consumer reads. Export snapshots remain bounded to their pinned prefix even when the seal covers a longer committed segment. Loki retains original JSONL mtime/checkpoint semantics; source reclamation remains disabled. Canonical writer/source packages do not import zstd. Enable through explicit read-only compressed-root mounts and config; default stays JSONL.

Tests cover raw→compressed continuation, missing raw with valid sealed export, corrupt compressed output, unchanged ZIP entries, replay/checkpoint semantics and read-only mounts. No object store, deletion or deployment.

## Completed checkpoint

Resolver is wired to NDJSON, full archived ZIP reconstruction, Loki replay and process state consumption. Explicit optional read-only configuration preserves JSONL defaults and canonical source ownership. Published compressed corruption is an error; missing unpublished representation falls back to raw. Loki still requires source file metadata, so source deletion remains forbidden.

Review performance findings were fixed: continuations and consumed segments check metadata/extent without full decompression, actual reads verify the logical digest, and each reader caches one frame. Tests cover raw-to-compressed pinned continuation, corrupt published files, missing raw in ZIP/export fixtures, consumer checkpoints and same-size corruption verification. Legacy no-manifest fixture data was converted to explicit committed manifests; no production raw fallback was introduced.

Validation: full Go suite, focused consumers/gateway/archive race, disposable PostgreSQL (including compression-only ZIP and database race), make check, build with VCS stamping disabled, Python 407 passed/3 skipped. No deployment, source deletion, production cursor reset or object-store operation. The first attempt to restore a legacy fixture fallback was rejected by automatic approval review; fixtures were upgraded instead.
