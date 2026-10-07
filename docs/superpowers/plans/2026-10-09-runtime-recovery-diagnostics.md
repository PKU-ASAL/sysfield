# Runtime recovery diagnostics implementation plan

Provide an explicitly scoped read-only CLI; diagnosis never transfers journal ownership or retries guest commands. Files: `scripts/runtime_recovery.py`, `tests/python/test_runtime_recovery.py`, `docs/operations/runtime-recovery-diagnostics.md`.

1. Add failing tests for unknown/malformed provider evidence, receipt identity mismatch, confirmed failure, uncertain admission, expired deadline, bounded pagination, redaction and private evidence creation.
2. Implement instance resolution through existing helpers, read-only PostgreSQL transaction with statement timeout and safe projections, bounded GET requests without redirects, receipt/inventory validation and conservative recommendations. Re-read journal versions after provider reads to detect racing controller changes.
3. Run focused unit tests; add command-boundary, timeout and CLI help tests. No Docker or production mutation during implementation.
4. Document invocation, exit codes, paginated/inconsistent snapshot limitations and official recovery actions. Commit for independent review.
