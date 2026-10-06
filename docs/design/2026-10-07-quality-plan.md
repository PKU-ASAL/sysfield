# Project guidance and quality gate implementation plan

Approved parent: 2026-10-07-review-remediation.md. This branch merges last.

1. Install supported ESLint 10, TypeScript ESLint, React Hooks and Prettier development tools; preserve npm lockfile. Enable recommended JS/TS checks and the two baseline Hooks rules (call ordering and exhaustive deps); exclude only generated output and dependencies.
2. Run lint against the existing source. Remove genuinely dead imports/calculations, use explicit conditionals for side effects, and stabilize auth-effect dependencies without adding blanket disables. Existing authentication/navigation/browser regression tests protect behavior.
3. Merge the completed feature PRs into the integration base before applying final formatting. Keep lint semantic corrections separate from mechanical Prettier changes.
4. Replace ignored AGENTS.md with a tracked CyberField guide; remove its ignore rule. Update architecture/operations and review status using actual test evidence. Add Makefile and Gitea CI lint/format checks including cmd Go formatting.
5. Verify npm ci, lint, format:check, typecheck, build, full browser suite, Go/vet, Python. Record database and E2E evidence from combined backend branch. Review, submit PR and merge after required checks.
