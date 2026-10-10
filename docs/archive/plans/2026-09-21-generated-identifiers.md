# Generated Identifiers and Validation Implementation Plan

> **For agentic workers:** REQUIRED SUB-SKILL: Use superpowers:executing-plans to implement this plan task-by-task. Steps use checkbox (`- [ ]`) syntax for tracking.

**Goal:** Make campaign and team identifiers server-owned, validate all resource-bound inputs at their first boundary, and return actionable client errors.

**Architecture:** Keep human display names separate from resource identifiers. Generate campaign IDs with the existing DNS-safe alphabet, keep deterministic assignment IDs, and validate campaign/team IDs through one shared core helper. The browser omits campaign/team IDs; automation may provide an explicitly valid campaign ID during the transition.

**Tech Stack:** Go domain/application/API, PostgreSQL baseline schema, React/Vite admin UI, Go and Playwright tests.

## Global Constraints

- Resource identifiers match `^[a-z0-9][a-z0-9-]{0,62}$`.
- Campaign display names and team display names may contain Unicode.
- Existing invalid legacy campaign IDs must be surfaced and rejected, never silently renamed.
- API validation errors are HTTP 400 with a field-specific message; conflicts are HTTP 409.
- Do not include `.env`, runtime data, or the generated offline archive in source changes.

### Task 1: Domain validation and generation

- [x] Add failing core tests for valid/invalid identifiers and generated campaign IDs.
- [x] Add shared identifier validation and server-side campaign ID generation.
- [x] Validate build input and team input before topology derivation.

### Task 2: API error contract and persistence constraints

- [x] Add handler tests for invalid campaign/team input returning 400.
- [x] Implement error mapping and database CHECK constraints for resource IDs.
- [x] Ensure legacy invalid rows are diagnosed rather than rewritten.

### Task 3: Admin UI and roster semantics

- [x] Add API handler coverage for omitted campaign ID and generated response.
- [x] Remove manual campaign ID input and show generated ID after creation.
- [x] Keep manual team creation server-generated; separate roster external student ID from internal team ID where the API permits.

### Task 4: Verification and operational cleanup

- [x] Validate existing database rows; the current invalid test campaign is explicitly left for operator cleanup before migration.
- [x] Run Go, Python, frontend, and migration checks.
- [ ] Rebuild the platform image and deploy the new backend after operator cleanup of the invalid legacy row.
