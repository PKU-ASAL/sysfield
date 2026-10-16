# Remote evidence interface boundary

User scope: interfaces, data contracts, tests and documentation only. No S3 implementation, SDK, credentials, network calls, migrations, task scheduling or deletion.

Define a provider-neutral port in internal/app/observationarchive. A segment identity includes instance, topology, sequence and original logical SHA-256. Physical objects (zstd data, frame index, seal) have distinct content-addressed keys, lengths and physical SHA-256 values. A verified receipt binds the exact descriptor to a provider revision and verification time; ETag alone is never SHA-256 evidence. Range reads use physical offsets and a verified receipt, return exact byte counts, and require callers to detect interrupted reads. Authorization, logical cursors, full bundle verification and catalog state changes remain outside the storage port.

Test key separation and input boundaries plus an in-memory fake demonstrating immutable uploads, digest verification, version-pinned range reads and missing objects. Update roadmap and operations to explicitly mark real remote behavior deferred. Validate focused Go tests, architecture rules and make check; commit the interface slice independently.

Completed interface slice: RemoteEvidenceStore, separate logical/physical identities, deterministic object keys, verified revision receipts, bounded physical range validation, error categories and a test-only in-memory implementation. Focused tests demonstrated missing definitions before implementation and pass after it. No changes to production assembly, worker, SQL, dependencies, network settings or deletion capabilities.

Validation: focused observationarchive tests and race, architecture tests, make check and documentation links passed. Independent review found no blockers; receipt version/time binding and errors.Is categories were clarified. These are interface/fake results only, not real provider integration verification.
