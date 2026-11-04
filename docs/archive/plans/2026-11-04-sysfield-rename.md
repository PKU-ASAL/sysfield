# sysfield technical naming migration

Baseline: main c463fe2. Target repository: git.pku.edu.cn/oslab/sysfield.

## Boundaries

- New CLI: sysfield. Service entry points: sysfield-match, sysfield-gateway,
  sysfield-access, sysfield-observation-consumer, sysfield-archive-worker.
- Root Go module: git.pku.edu.cn/oslab/sysfield; service module appends /services/match.
- New settings use SYSFIELD_*, new browser sessions require login, theme preference
  is migrated once. API routes and /match hosting are unchanged.
- Published SQL checksums, immutable scenario bundles, historical documents and
  observation evidence are not rewritten. Legacy Sysbox protocol is negotiated
  explicitly; readers accept old observation node fields without mutating archives.
- Existing running containers, databases, volumes, secrets and source repository
  remotes are untouched. Existing installations require an offline config/volume
  mapping migration. New defaults must never silently open an old or empty store.

## Work

1. Inventory active identifiers; update modules, entry points, configs, build,
   tests, current docs and generated client files as one atomic source migration.
2. Implement explicit environment conversion and storage mapping; fail closed on
   legacy config at normal launch. Retain backup tooling's old-label/path reads.
3. Handle browser logout/theme migration, evidence reader compatibility and external
   Sysbox protocol negotiation. Rebuild the pinned Tetragon integration separately.
4. Validate frozen migrations/scenarios, imports, Go unit/contract/database tests,
   Python, UI build/lint/types and browser suites. Review migration safety.
5. Commit on refactor/sysfield-rename and publish main to the empty sysfield remote
   without rewriting the original repository or deploying to current instances.

## Validation result

- Root/service module builds and service unit/contract tests passed.
- Local build/check uses GOFLAGS=-buildvcs=false only because this agent's /tmp
  worktree cannot obtain a VCS stamp; Docker builds use normal repository inputs.
- Python: 507 passed, 3 skipped.
- Match browser: 287 passed; public sites: 36 passed; benchmark publisher: 4 passed.
- Disposable PostgreSQL integration passed; migration hashes and 493 scenario,
  fixture and SQL files are byte-identical to the source main baseline.
- Pinned Tetragon daemon + embedded tests built successfully without starting a sensor.
- Migration converter review fixed selector, interpolation and exceptional gateway
  key mapping; synthetic conversion + Compose parsing tests passed.
- No existing runtime or production dataset was modified; real data-plane and
  production backup/restore acceptance remain deployment gates.
