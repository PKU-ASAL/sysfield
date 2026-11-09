# Dev integration review and acceptance

> 历史审查记录：路径、命令与验收结论对应文档日期，不作为当前操作指南。现行文档见[文档导航](../README.md)。
Baseline: origin/dev 30c88a8; reviewed implementation head c5ee79a (11 commits).

Scope: explicit scenario visibility; account registration, invitations, suspension and coded enrollment; source storage preflight; immutable seals; durable compression queue; local worker and verified readers; remote interfaces only.

Identity review: no confirmed blocker in account or enrollment boundaries. Database transactions and tests inspected; focused Go HTTP/core/build/gateway tests passed. Existing scenario revisions without policy deliberately fail closed and require republishing.

Storage review confirmed one P2: SIGKILL staging residue permanently exhausts compression quota. Added a deterministic 49 MiB residue / 64 MiB quota regression (failed before fix), then recovery under exclusive output lock for generated numeric temporary basenames only. Canonical, published and unknown files remain untouched. Focused race verification recorded at final acceptance. No other confirmed blocker found in canonical source, lease fencing, compression or export review.

Runtime preflight: this host runs cyberfield-demo, active Sysbox environments and an existing cfwg0. No verified SYSBOX_IMAGE was supplied for a separate idle host. No services stopped, no existing instances mutated, no runtime cleanup attempted. AGENTS requires isolated idle host for real Docker/Sysbox/WireGuard/Tetragon acceptance. Disposable PostgreSQL/filesystem and mocked upstream verification do not constitute this runtime acceptance.

Final review: identity/enrollment review found no blocker; storage review found and fixed compression staging residue after SIGKILL (safe worker-owned numeric temp cleanup), plus resumable per-segment discovery and output-parent fsync. Compressed-read review found and fixed full-decode-on-every-continuation performance regression; metadata checks now separate from actual content verification.

Health UI: administrator-only `/v1/platform/observation-health` reports source readiness/reason/freshness, archive/quota/filesystem capacity, seal failures, compression backlog/failures and catalog sealed/compressed counts. The platform overview displays distinct health states through existing ResourceState/Card/Badge primitives. API/upstream/database failures return 503 and no raw paths/errors.

Validation: full Go suite, disposable PostgreSQL/race suites for queue/compression/recovery, Python 407 passed/3 skipped, production-preview browser 118 passed, make check, and build with VCS stamping disabled. Host preflight showed many existing containers, active Sysbox assignments, `cyberfield-demo`, and existing WireGuard; no existing service was stopped or cleaned. No independent idle host or verified SYSBOX_IMAGE was provided, so real Docker/Sysbox/WireGuard/Tetragon acceptance remains pending and must be run serially on a separate host.
