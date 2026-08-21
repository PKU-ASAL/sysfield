# Phaser Web Console Implementation Plan

> **For agentic workers:** REQUIRED SUB-SKILL: Use superpowers:subagent-driven-development (recommended) or superpowers:executing-plans (recommended). Steps use checkbox (`- [ ]`) syntax for tracking.

**Goal:** Deliver a role-separated Web Console with a read-only CyberField room projection, real-time SSE updates, and a Phaser 3 topology scene, while preserving API-owned competition actions.

**Architecture:** Add a typed room projection layer to the existing HTTP API. Serve initial snapshots over REST and role-filtered state events over SSE. Add a separate `web/` application using React and Phaser 3; the browser only calls public CyberField APIs and never Sysbox or the database.

**Tech Stack:** Go 1.22+, existing `net/http`, PostgreSQL-backed repositories, SSE, React, TypeScript, Vite, Phaser 3, Vitest, Playwright.

## Global Constraints

- Phaser owns spatial rendering only; the Web shell owns auth, routing, forms, confirmations, and accessibility.
- Team projections contain only owned Assignment/Sandbox topology and participant-safe events.
- Admin projections may include detailed observation references but never secrets, private keys, profile tokens, provider handles, or host paths.
- Mutating actions use existing CyberField APIs, idempotency keys, and expected versions.
- No direct database business-state mutation from Web code or tests.
- Preserve the existing `make pilot-gate` backend gate.

### Task 1: Add Typed Room Projections

**Files:**
- Create: `internal/transport/httpapi/room_projection.go`
- Create: `internal/transport/httpapi/room_projection_test.go`
- Modify: `internal/transport/httpapi/server.go`
- Modify: `api/openapi.yaml`

**Interfaces:**
- Consumes: `competition.CompetitionRepository`, `SandboxQueries`, `connectionQueries`.
- Produces: `GET /v1/me/rooms/{assignment}` and `GET /v1/admin/rooms/{assignment}` returning `RoomSnapshot`.

- [ ] Write tests proving a team receives only its own assignment and bounded node/link state, while admin receives the same room plus observation references.
- [ ] Run `go test ./internal/transport/httpapi -run Room -count=1` and observe the missing route/type failure.
- [ ] Implement public DTOs with `schema_version`, `room_id`, `revision`, `topology.nodes`, `topology.links`, `events`, and `capabilities`; map Sandbox and connection states without provider handles.
- [ ] Add team ownership and competition-running checks; add admin authentication and routes.
- [ ] Update OpenAPI and run focused tests plus OpenAPI validation.
- [ ] Commit `feat: expose role-filtered room snapshots`.

### Task 2: Add Role-Filtered SSE Events

**Files:**
- Create: `internal/transport/httpapi/room_events.go`
- Create: `internal/transport/httpapi/room_events_test.go`
- Modify: `internal/transport/httpapi/server.go`

**Interfaces:**
- Consumes: room snapshot builder and persisted bounded audit/state events.
- Produces: `GET /v1/me/rooms/{assignment}/events` and `/v1/admin/rooms/{assignment}/events` with `Last-Event-ID` cursor support.

- [ ] Write tests for event schema, team field filtering, cursor replay, duplicate suppression, and expired cursor snapshot-reset behavior.
- [ ] Run focused tests and observe the missing stream behavior.
- [ ] Implement an in-process bounded event broker with sequence IDs, reconnect replay, keepalive comments, and polling-safe degraded behavior.
- [ ] Ensure each stream re-authorizes the room and closes on request cancellation.
- [ ] Run focused tests, race tests, and `git diff --check`.
- [ ] Commit `feat: stream room state events over SSE`.

### Task 3: Scaffold Web Console Shell

**Files:**
- Create: `web/package.json`, `web/tsconfig.json`, `web/vite.config.ts`, `web/index.html`
- Create: `web/src/main.tsx`, `web/src/app/App.tsx`, `web/src/app/routes.tsx`
- Create: `web/src/api/client.ts`, `web/src/api/rooms.ts`, `web/src/realtime/useRoomEvents.ts`
- Create: `web/src/styles/tokens.css`, `web/src/styles/app.css`
- Create: `web/tests/api.test.ts`

**Interfaces:**
- Consumes: room snapshot REST endpoints and SSE event DTOs.
- Produces: responsive admin/team shell with explicit role route and loading/error/degraded states.

- [ ] Write API client tests for auth headers, JSON decoding, reconnect cursor, and non-2xx errors.
- [ ] Run `npm test` and observe the unimplemented client failure.
- [ ] Implement Vite React shell, typed API client, route guards, status panels, and SSE hook with polling fallback.
- [ ] Keep mutating controls as typed placeholder callbacks until existing APIs are wired.
- [ ] Run `npm test` and `npm run build`.
- [ ] Commit `feat: add Web Console shell`.

### Task 4: Add Phaser Topology Scene

**Files:**
- Create: `web/src/phaser/TopologyScene.ts`
- Create: `web/src/phaser/RoomCanvas.tsx`
- Create: `web/src/phaser/roomModel.ts`
- Create: `web/tests/roomModel.test.ts`

**Interfaces:**
- Consumes: versioned `RoomSnapshot` topology and event DTOs.
- Produces: pan/zoom, node/link selection, event pulse effects, and typed selection callbacks to the Web shell.

- [ ] Write pure model tests for bounded state colors, event application, missing node handling, and normalized layout.
- [ ] Run focused tests and observe missing model behavior.
- [ ] Implement Phaser scene with no direct network calls; update it only from React props and emit selection intents.
- [ ] Add responsive canvas sizing and an explicit degraded connection overlay.
- [ ] Run model tests and production build.
- [ ] Commit `feat: render CyberField rooms with Phaser`.

### Task 5: Build Admin and Team Room Views

**Files:**
- Create: `web/src/admin/AdminDashboard.tsx`, `web/src/admin/PreparationMatrix.tsx`, `web/src/admin/AdminRoom.tsx`
- Create: `web/src/team/TeamAssignments.tsx`, `web/src/team/TeamRoom.tsx`, `web/src/components/NodePanel.tsx`
- Create: `web/tests/room-access.spec.ts`

**Interfaces:**
- Consumes: shell, room API, SSE hook, and Phaser canvas.
- Produces: admin overview + room entry and team assignment + controlled room actions.

- [ ] Write browser tests proving team A cannot load team B room data and admin can view both rooms.
- [ ] Implement tables, room thumbnails, preparation filters, node detail panel, profile/rotate/Canary action adapters, and confirmation dialogs outside Phaser.
- [ ] Display last-observed time and degraded connection state; never render raw observation payloads to teams.
- [ ] Run `npm test`, `npm run build`, and Playwright against a test API.
- [ ] Commit `feat: add admin and team room consoles`.

### Task 6: Deployment and Acceptance

**Files:**
- Create: `deployments/compose/Dockerfile.web`
- Modify: `deployments/compose/compose.yaml`, `Makefile`, `docs/operations/production-compose.md`
- Create: `web/README.md`

**Interfaces:**
- Consumes: built Web assets and CyberField API base URL.
- Produces: Compose-deployable static Web Console and a browser acceptance gate.

- [ ] Add a static web container with immutable build output and configurable API origin.
- [ ] Add healthcheck, Compose dependency, and `make web-build`/`make web-test` targets.
- [ ] Run backend tests, web tests, build, Compose config validation, and browser room smoke test.
- [ ] Commit `feat: deploy Web Console with Compose`.
