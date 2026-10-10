# HTTP and PostgreSQL contract boundaries

1. Add a failing architecture check forbidding production HTTP imports of the PostgreSQL adapter.
2. Move assignment and campaign read models and read ports to separate `assignmentquery` and `campaignquery` application packages.
3. Move browser identity/session/local credential, enrollment, announcements, administrator invitation and access-code contracts to their own small application packages. Read interfaces contain no mutation methods; stores compose reader and writer roles as needed.
4. Share a minimal application `query.ErrNotFound` sentinel, retaining the existing HTTP error text. Move local password and campaign enrollment errors to their respective contracts. PostgreSQL maps driver errors at the boundary; no permanent aliases remain.
5. Update HTTP consumers, PostgreSQL implementations and existing test fixtures mechanically, preserving SQL, JSON tags, authorization checks, transactions and nil/empty behavior.
6. Run architecture, HTTP/authentication, full Go tests with a real isolated PostgreSQL database and vet. Add compile-time adapter conformance checks. Keep any application-to-application dependency allowlist explicit and limited to named contracts.

This PR changes ownership of contracts, not authentication, scoring transactions, API behavior or deployment configuration.

## Verification

The new HTTP import check first failed on the existing PostgreSQL dependency, then passed after migration. Full `go test ./... -count=1` with the isolated integration PostgreSQL database and `go vet ./...` passed. New contract packages depend only on core and the standard library, so no additional application dependency exceptions were needed. Existing authentication, authorization, JSON and persistence tests remain the behavior checks; this refactor adds no duplicate behavioral implementation tests.
