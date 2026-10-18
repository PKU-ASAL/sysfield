# Observation compression scheduling and worker

Implement source-owned background sealing of retired (not currently open) segments under the source archive ownership lifetime. Existing filesystem manifests and seals are the replay source after restart. Never make the source depend on PostgreSQL or compress on the capture callback.

A new opt-in cyberfield-archive process scans read-only committed manifests and verified seals, atomically registers immutable metadata plus an idempotent compress task, claims one slot at a time, and writes only a separate bounded representation directory. A new migration 024 stores the verified local representation. Commit representation, sealed→compressed state and task completion atomically under a live lease-token fence. Failed publication retains canonical bytes; interrupted claims expire and retry verifies already-published files.

Tests: retired-only source seal and restart; source lock lifetime; discovery rejects corrupt seals and paths; queue completion rollback and stale lease; compression crash replay and capacity refusal. Verify focused tests then database race, Go suite, Python, check/build and pinned sensor build. No remote upload, automatic source deletion, or deployment.

## Completed checkpoint

Implemented source-owned retired-only sealing, opt-in archive profile and packaged worker, read-only discovery, cursor continuation/per-segment error isolation, durable output-directory publication, bounded staging, and atomic registration/compression completion. Missing completed derived artifacts are requeued and rebuilt from retained canonical evidence. No remote/deletion actions.

Validation: complete Go suite; source/archive/compression/app race tests; disposable PostgreSQL race including publication-before-DB crash recovery, stale tokens and missing-file regeneration; make check; build with VCS stamping disabled; Python 406 passed/3 skipped. Pinned Tetragon build and embedded cmd/server tests passed (source tree 02db6d8ed3d5218f55d150e336dc382b315d32c7176e9969592f1dd376fa7689). Independent review blockers (scan starvation and parent fsync) were fixed and re-reviewed.

Limits: no production deployment or real disk-fault E2E; output duplicates source and does not free source quota. Open segments await rotation/restart. Cursor resumes within the process, resets on restart. Synchronous source hashing can exceed the nominal context budget on a slow disk. Corrupt artifacts are retained for investigation; no auto-deletion. Canonical exports still use JSONL.
