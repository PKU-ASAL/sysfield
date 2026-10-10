# Live E2E Token Preflight Implementation Plan

> **For agentic workers:** REQUIRED SUB-SKILL: Use superpowers:executing-plans to implement this plan task-by-task.

**Goal:** Make `make e2e-live` use only a pre-created token file and fail early with clear configuration and health checks.

**Architecture:** Keep isolated-stack settings in `tests/e2e/env/e2e.env`; add a secret-free `live.env.example` for remote deployment settings. Move live validation into `scripts/e2e_acceptance.py`, remove cookie-based credential issuance, and expose a standalone Make preflight target that the live target invokes first.

**Tech Stack:** Python 3 standard library, pytest, GNU Make, shell launcher.

## Global Constraints

- Live authentication accepts only `E2E_TOKEN_FILE`.
- Token contents must never be printed or committed.
- `E2E_BASE_URL` must be a clean HTTP(S) origin without credentials, path, query, or fragment.
- The preflight must verify token file existence, regular-file type, non-empty content, and permissions no wider than `0600`.
- The preflight must check `/health` before pytest starts.

### Task 1: Token-only launcher validation

**Files:**
- Modify: `scripts/e2e_acceptance.py`
- Test: `tests/python/test_e2e_acceptance.py`

- [ ] Add failing tests for rejecting cookie-only live config, missing token files, unsafe token permissions, and accepting a valid token.
- [ ] Remove `live_token()` and cookie handling; require `E2E_TOKEN_FILE` in `settings()`.
- [ ] Add `preflight_live(config)` to validate URL, token file, permissions, and `/health`.
- [ ] Run focused launcher tests.

### Task 2: Make entrypoints and template

**Files:**
- Create: `tests/e2e/env/live.env.example`
- Modify: `Makefile`
- Test: `tests/python/test_make_suites.py`

- [ ] Add the secret-free live template.
- [ ] Add `e2e-live-preflight` and make `e2e-live` invoke it before the launcher.
- [ ] Keep `CONFIG` explicit and fail if omitted, with a command showing the template path.
- [ ] Add dry-run assertions for both targets.

### Task 3: Documentation and full verification

**Files:**
- Modify: `tests/e2e/README.md`
- Modify: `docs/archive/acceptance/2026-10-02-e2e-launchers.md`
- Modify: `docs/archive/design/full-platform-e2e.md`

- [ ] Document token creation outside the repository, file permissions, preflight, and the standard command.
- [ ] Remove cookie-based live examples.
- [ ] Run launcher, Make, and Python test suites; inspect `git diff --check`.
