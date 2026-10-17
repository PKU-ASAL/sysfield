# Seekable observation compression implementation

Add a sealed-segment-only zstd representation with an explicit frame index. Each bounded uncompressed block is an independent zstd frame; the sidecar records logical offset, compressed offset/length, logical length and source SHA-256. Compression writes a temp file, verifies decompressed length/hash against the seal, fsyncs and publishes the representation atomically. Existing JSONL remains authoritative and is never deleted or replaced.

The logical reader will be extended later to resolve local JSONL, compressed and remote representations through the same SegmentRef. This phase provides the format and writer plus corruption/truncation/interrupted-output tests; no maintenance worker or local reclamation is enabled.

Completed: independent observationcompression adapter with fixed zstd dependency, bounded independent frames, logical/physical index, seal verification, atomic no-overwrite publication, complete digest verification, random reads and cancellation/truncation/conflict tests. The package is excluded from the pinned Tetragon source tree; no worker or reclamation invokes it.
