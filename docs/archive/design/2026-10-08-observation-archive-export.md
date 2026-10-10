# Authorized canonical archive export

Implement only after the capacity and alarm acceptance stages finish. User has
approved archive-based streaming export as stage 2 after stages 1 and 3.

A new gateway export route returns bounded NDJSON chunks over canonical committed
archive records, independent of Loki and timestamp-group limits. The client can
resume through arbitrarily many ordinary records sharing one timestamp. Keep
a read-only archive mount; never grant Docker socket access or a second writer.

Application service contracts contain Snapshot (TailSequence,TailBytes,PrefixDigest),
Position (Sequence,Offset), Record and Reader ports. The file adapter validates
and directory-syncs the manifest, confines paths to the authorized topology,
rejects symlinks and checks segment watermarks. Gateway reuses authorization and
binds assignment, generation topology, snapshot and next position in signed
opaque cursors. No alternate legacy live capture executor or second WAL.

Freeze the manifest prefix and last segment watermark at the first request.
Later appended bytes/segments are excluded. Verify normalized prefix metadata
on continuation; deleted/truncated/changed metadata is an explicit conflict,
not an empty result. A metadata hash is not a content checksum and does not
promise detection of malicious in-place modifications to append-only evidence.
No manifest with historical random JSONL means explicit unsupported state,
not silently successful empty export. A truly missing archive is not captured.

NDJSON record envelopes identify stable event_id and segment/offset plus raw
event JSON. Exactly one final checkpoint envelope carries complete/next_cursor,
count and snapshot identity. An error/disconnect after headers never emits a
successful checkpoint. Clients must advance only after validating a complete
trailer; replaying the previous cursor is allowed and deduplicated by position.

Default chunk target8MiB, at most4096records and30s write deadline. Stream one
record at a time. A single valid record may exceed the chunk target up to the
archive's64MiB record bound and occupies its own chunk; larger records fail.
The gateway sets a real HTTP write deadline, not only a context deadline.
Bound metadata input and cursor length. No server-side unbounded snapshot cache.

Update OpenAPI, literal route inventory, nginx/Vite routes, Compose readonly
mount and CLI resumable output. Test >4999identicaltimestamps and >16MiB total,
append during export, interruption/no trailer, corrupted or missing segments,
cross-team/generation cursor reuse, path/symlink escapes and slow/disconnected
clients. Distinguish fixture-auth adapter tests from real deployment smoke.
