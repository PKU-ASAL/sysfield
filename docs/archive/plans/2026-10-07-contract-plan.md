# API contract repair implementation plan

Approved parent design: docs/archive/design/2026-10-07-review-remediation.md.

1. Add `tests/contract/route_parity_test.go`: parse production HTTP Go files with go/parser; collect literal HandleFunc registrations (including conditional routes), reject dynamic registrations, compare exact method/path sets against OpenAPI /v1 operations. Test scanner on literal, conditional and dynamic examples.
2. Run `go test ./tests/contract -run 'TestHTTPRoute' -count=1`. Expect parity failure naming the 17 missing operations; scanner cases pass.
3. Add those operations to `api/cyberfield.v1.yaml`, with schemas derived from handler/wire projection types, path/query/body inputs, browser permissions, errors and conditional inventory 404. Reuse existing scoreboard schemas. Preserve JSON names and nullable values.
4. Add schema assertions for inventory, announcement, import and history responses and scan all local refs/path parameters for completeness. Run `go test ./tests/contract ./internal/adapter/httpapi -count=1`.
5. Commit contract and tests, independently review, push PR; recheck activation statuses against the final activation branch before merge.
