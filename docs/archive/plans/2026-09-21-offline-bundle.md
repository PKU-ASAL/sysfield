# Offline Bundle Implementation Plan

> **For agentic workers:** REQUIRED SUB-SKILL: Use superpowers:subagent-driven-development (recommended) or superpowers:executing-plans to implement this plan task-by-task. Steps use checkbox (`- [ ]`) syntax for tracking.

**Goal:** Produce and install one checksummed Linux amd64 archive containing independently loadable CyberField platform and official scenario images.

**Architecture:** A standard-library Python tool resolves Compose images, validates an explicit scenario image manifest, creates two Docker archives and a minimal runtime tree, then verifies and safely installs it. Make exposes pack/up without embedding secrets.

**Tech Stack:** Python 3.12 stdlib, Docker Engine/Compose, Make, pytest.

## Global Constraints

- Never include `.env`, `.env.dsh`, backups, volumes, caches, private keys, or runtime artifacts.
- `offline-up` must use `--pull never --no-build` and verify SHA-256 before `docker load`.
- Platform and scenario images remain separately importable; first release is linux/amd64 only.

---

### Task 1: Manifest and pure validation
- [ ] Add failing tests for image-list parsing, official HCL coverage, path traversal and checksum failure.
- [ ] Implement pure helpers and an explicit sorted scenario image manifest.
- [ ] Run focused pytest.

### Task 2: Pack and install workflows
- [ ] Implement platform build/image resolution, amd64 inspection, Docker save, runtime copy, manifest/checksum and deterministic tar.gz.
- [ ] Implement safe extraction, group selection, target preflight, Docker load and offline Compose start.
- [ ] Add Make targets and CLI dry-run/list commands; run unit tests.

### Task 3: Artifact and smoke validation
- [ ] Generate the real archive, verify checksums and list both Docker archives.
- [ ] Import groups independently and validate Compose with pull/build disabled.
- [ ] Document target-host prerequisites and commands; run repository test gates.
