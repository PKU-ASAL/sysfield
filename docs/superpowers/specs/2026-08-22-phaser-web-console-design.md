# CyberField Phaser Web Console Design

## Goal

Build a web console with two views over the same CyberField control plane:

- an administrator console for competition preparation, health, lifecycle, and audit;
- a team room for controlled exploration of an assigned Sandbox topology.

The product should feel like an interactive AI cyber range, while all competition
state changes remain governed by CyberField's existing API, version checks,
permissions, and durable workflows.

## Design Decision

Use a conventional Web application shell with Phaser 3 as an embedded topology
scene module. Phaser owns spatial rendering and exploration interactions. The
Web shell owns routing, authentication, forms, tables, confirmations, error
states, accessibility, and all lifecycle operations.

Phaser never calls Sysbox, PostgreSQL, River, or privileged host APIs. It consumes
an explicit, role-filtered room snapshot and event stream from a Web Console BFF
(backend-for-frontend) or a thin API gateway.

```text
Browser
  |
  +-- Web shell: auth, routes, tables, forms, actions
  |
  +-- Phaser scene: topology, nodes, links, event effects
  |
  v
Web Console BFF / API gateway
  |-- REST: competition, assignments, connections, profile, canary
  |-- SSE: role-filtered room snapshots and events
  v
CyberField API
  v
PostgreSQL / River / Ingress Agent / Sysbox
```

The BFF is optional as a separately deployed process. For the first version it
may be served by the existing CyberField API process or by a small web adapter,
but its DTOs and event contracts must remain separate from domain persistence
models.

## Views

### Administrator Console

The initial route is a traditional control center, not a game scene.

- competition state, phase, remaining time, and error count;
- team room thumbnails with Sandbox, node health, initialization progress,
  active connections, Canary state, and latest failure;
- preparation matrix filtered by team, challenge, Sandbox, stage, and failure
  class;
- room detail with a Phaser topology overview and a Web side panel;
- observation/audit view for Agent gateway events, host EDR events, service
  probes, and network events;
- explicit confirmation dialogs for replace, end, destroy, and archive.

The administrator may see all three event layers: node status, topology events,
and detailed observation references. Raw payload retention remains governed by
the existing observation policy and is not embedded into Phaser state.

### Team Console

The team sees only its own assignments and rooms.

- assignment list with challenge, Sandbox status, and connection state;
- room route containing the Phaser topology scene;
- node selection opens a Web panel with service status, exposed ports,
  reachable neighbors, recent allowed events, and challenge hints;
- controlled actions: create/download a one-time WireGuard profile, rotate a
  profile, inspect connection status, submit Canary, and request a hint;
- no arbitrary shell, host operation, Sysbox command, or cross-Sandbox query.

The team receives node status and topology events. Detailed Agent, SysArmor,
Falco, Tetragon, and raw traffic events remain administrator-only.

## Phaser Scene Contract

The scene receives a versioned JSON document, independent of database structs:

```json
{
  "schema_version": 1,
  "room_id": "assignment-public-id",
  "revision": "scenario-revision-id",
  "topology": {
    "nodes": [{"id":"web","label":"Web","kind":"service","state":"healthy","x":0.42,"y":0.48}],
    "links": [{"id":"web-db","from":"web","to":"db","state":"allowed"}]
  },
  "events": [{"id":"event-id","type":"service.healthy","node_id":"web","at":"..."}],
  "capabilities": {"profile": true,"rotate": true,"canary": true,"hints": true}
}
```

Properties:

- node positions are normalized coordinates or server-authored layout hints;
- stable public IDs are safe for the current viewer and never expose provider
  handles, host paths, secrets, private keys, or internal topology names;
- `state` is a bounded enum, not arbitrary vendor text;
- event IDs and sequence numbers support reconnect and deduplication;
- the same schema serves the administrator room overview and the team room,
  with fields filtered by role.

Phaser interactions are intentionally narrow:

- pan and zoom;
- select node or link;
- focus a recent event;
- toggle topology layers;
- open the Web side panel.

Actions are emitted to the Web shell as typed intents. The shell calls the
corresponding authenticated REST API and then waits for the SSE state update.
The scene itself never assumes that an action succeeded.

## Realtime Model

Use REST for initial snapshots and commands, and Server-Sent Events for updates.

- `GET /v1/me/rooms/{room}` returns the role-filtered room snapshot;
- `GET /v1/admin/rooms/{room}` returns the administrator projection;
- `GET /v1/me/rooms/{room}/events` and the admin equivalent stream events;
- each event has `schema_version`, `sequence`, `id`, `type`, `occurred_at`, and
  a bounded payload;
- the client sends `Last-Event-ID` on reconnect;
- the server may return a fresh snapshot when the cursor is expired;
- polling remains the fallback when SSE is unavailable.

The first implementation can derive events from persisted audit/state changes
and bounded observation records. It must not pretend that a missing event source
is real-time; the UI shows a degraded connection indicator and the last observed
timestamp.

## Security and Fairness

- Web authentication maps to the existing admin token or Team token model;
- every BFF request is authorized before producing a projection;
- team room IDs are opaque and ownership-filtered;
- administrator projections are never reused for team requests;
- detailed observation payloads are never included in team SSE;
- all commands carry idempotency keys and expected versions where supported;
- dangerous actions are unavailable in the Phaser scene and require Web-shell
  confirmation;
- secrets, profile tokens, private keys, provider handles, host paths, and raw
  Sysbox state are excluded from browser logs, analytics, and scene snapshots.

## Suggested Repository Layout

Keep frontend code separate from CyberField domain packages:

```text
web/
  package.json
  src/
    app/                 # routing, auth, query/cache, shell layout
    api/                 # typed REST/SSE clients and DTOs
    components/          # tables, panels, dialogs, status badges
    admin/               # administrator views
    team/                # team views and controlled actions
    phaser/              # Phaser boot, scenes, render models
    realtime/            # SSE connection, cursor, reconnect, fallback
    styles/              # design tokens and responsive layout
  tests/
```

The initial frontend can use React plus Phaser 3 and a small query/cache layer.
No frontend framework concept should leak into CyberField domain packages.

## Delivery Stages

1. Add typed public projections and a read-only room snapshot endpoint.
2. Add SSE event projection with reconnect, cursor, and polling fallback.
3. Build the administrator console with tables and room thumbnails.
4. Build the reusable Phaser topology scene and node detail panel.
5. Build the team room with profile, rotation, Canary, and hint actions.
6. Add role-isolation, reconnect, stale-version, and full competition E2E tests.

The first milestone should be read-only admin and team room views plus a real
Phaser topology. Mutating actions are added only after the projection and event
contracts are stable.

## Testing and Acceptance

- DTO tests prove that admin and team projections contain different fields;
- SSE tests prove cursor replay, deduplication, reconnect, and snapshot reset;
- browser tests prove a team cannot enumerate another team's room or events;
- Phaser tests cover node selection, event application, layout, and degraded
  connection rendering;
- API integration tests prove profile rotation, Canary submission, and hint
  requests remain public API operations;
- the existing `make pilot-gate` remains the backend gate;
- a browser E2E gate drives one two-team competition through the console and
  verifies final zero residue.

## Explicit Non-Goals

- Phaser is not a terminal or generic remote execution console;
- the browser does not connect directly to WireGuard or Sysbox APIs;
- no raw EDR/PCAP payload is rendered to participants in the first version;
- no 3D engine is introduced before the 2D topology interaction proves useful;
- no competition semantics are added to Sysbox.
