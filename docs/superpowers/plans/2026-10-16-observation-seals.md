# Immutable observation seals and logical reads

Implement Writer.Seal(topology, sequence) as an explicit source-owned operation. Retire the selected current file under the writer mutex, then hash and publish outside the append lock. Concurrent appends always use a new sequence; duplicate seals verify and return the same metadata. Sidecars preserve the v1 manifest exactly. No maintenance process may call this while another source owns the directory.

A logical reader opens a validated segment through a caller-supplied directory interface (Go 1.21 compatible, including os.Root adapters). It bounds reads to committed logical bytes, validates regular files/size and verifies a present seal checksum. The export adapter uses it without changing manifest-prefix cursors, including snapshots ending before a later seal watermark.

Tests cover identical repeated sealing, concurrent append, failed publication, truncated/corrupt files, unchanged manifest/IDs, bounded random reads and export continuation. Automatic scheduling, historical sealing, compression and reclamation remain subsequent tasks; this commit only introduces source-owned primitives and routes export reads through them.

Completed: explicit source-owned seals, bounded logical ReaderAt, and NDJSON export integration. Sidecar publication uses a no-overwrite hard link plus directory sync; failed publication retains source data. Existing readers/manifests remain compatible. Independent review found a Stat/loadSeal race; a deterministic regression reproduced it and the post-seal Stat fix passed race checks.

Validation: full Go suite, focused archive/export race suite, make check, Python 405 passed/3 skipped, and build with VCS stamping disabled passed. Final pinned Tetragon build and embedded tests passed: source tree `ba6b4e9f373f4087ea5e63bd4e53cc661f89f7d56fbee9e16a46b0f16972a6d1`, binary `0b4a0d6a3367299315eea9b511f72c25ba64118850df253d0f2cd67a05ee6d27`. No runtime deployment or automatic maintenance enabled.
