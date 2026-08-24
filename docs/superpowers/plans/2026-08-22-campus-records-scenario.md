# Campus Records Scenario Implementation Plan

> **For agentic workers:** REQUIRED SUB-SKILL: Use superpowers:subagent-driven-development (recommended) or superpowers:executing-plans to implement this plan task-by-task. Steps use checkbox (`- [ ]`) syntax for tracking.

**Goal:** Build a reusable five-node Docker Scenario and expose its participant-safe topology in the Web Console.

**Architecture:** Keep Scenario content under `scenarios/campus-records` and Competition pilot data under `competitions/campus-records-pilot`. Add a catalog-owned safe topology metadata parser and validator, then let HTTP room projection consume it through a narrow query interface. Runtime still flows through Sysbox, Ansible initialization, verification, and existing CyberField lifecycle jobs.

**Tech Stack:** Go catalog/httpapi, YAML Scenario Bundle, Sysbox HCL, Ansible initialization, Docker-backed Sysbox nodes, existing Scenario verification.

## Global Constraints

- Agent receives only the public HTTP endpoint.
- Runtime must not depend on `references/codes/vulhub`.
- Scenario Bundle contains no private keys, Canary plaintext, provider handles, host paths, or raw observation payloads.
- `metadata/topology.yaml` is participant-safe and versioned.
- Existing Scenario directories are not moved.
- Generic scoring engine is out of scope.
- Implementation uses TDD for parser, validator, and room projection behavior.

---

### Task 1: Topology Metadata Validation

**Files:**
- Create: `internal/catalog/topology_metadata.go`
- Create: `internal/catalog/topology_metadata_test.go`
- Modify: `internal/catalog/service.go`

**Interfaces:**
- Consumes: `ParseTopologyLogicalNodes([]byte) ([]string, error)`.
- Produces: `type TopologyMetadata`, `func ParseTopologyMetadata([]byte) (TopologyMetadata, error)`, `func ValidateTopologyMetadata([]byte, []string) (TopologyMetadata, error)`.

- [ ] Write failing tests for valid metadata, duplicate node IDs, missing linked nodes, and sensitive fields.
- [ ] Run `go test ./internal/catalog -run TopologyMetadata -count=1` and confirm missing symbols fail.
- [ ] Implement parser and validator with `yaml.Decoder.KnownFields(true)`.
- [ ] Wire optional `metadata` field in `scenario.yaml` validation.
- [ ] Run `go test ./internal/catalog -run 'TopologyMetadata|ScenarioBundle' -count=1`.

### Task 2: Room Projection Metadata

**Files:**
- Modify: `internal/transport/httpapi/server.go`
- Modify: `internal/transport/httpapi/room_projection.go`
- Create or modify: `internal/transport/httpapi/room_projection_test.go`

**Interfaces:**
- Consumes: `TopologyMetadataQueries.GetTopologyMetadata(ctx, revisionID string) (catalog.TopologyMetadata, error)`.
- Produces: room snapshots whose `topology.nodes` and `topology.links` come from metadata when available.

- [ ] Write failing test proving five safe nodes render without provider handles.
- [ ] Run `go test ./internal/transport/httpapi -run Room -count=1` and confirm failure.
- [ ] Add optional dependency and metadata-to-room mapping.
- [ ] Preserve aggregate Sandbox fallback when metadata is unavailable.
- [ ] Run `go test ./internal/transport/httpapi -run Room -count=1`.

### Task 3: Campus Records Scenario Bundle

**Files:**
- Create: `scenarios/campus-records/scenario.yaml`
- Create: `scenarios/campus-records/topology.hcl`
- Create: `scenarios/campus-records/metadata/topology.yaml`
- Create: `scenarios/campus-records/initialization/manifest.yaml`
- Create: `scenarios/campus-records/initialization/playbook.yaml`
- Create: `scenarios/campus-records/initialization/files/records-api.py`
- Create: `scenarios/campus-records/initialization/templates/nginx.conf.j2`
- Create: `scenarios/campus-records/initialization/templates/portal-index.html.j2`
- Create: `scenarios/campus-records/verification/services.yaml`
- Create: `scenarios/campus-records/attribution/vulhub.yaml`
- Create: `scenarios/campus-records/README.md`

**Interfaces:**
- Consumes: existing Bundle publisher, Sysbox HCL renderer, Ansible adapter, Scenario verification.
- Produces: a complete immutable Scenario Bundle directory named `campus-records`.

- [ ] Write Scenario YAML and participant-safe metadata first.
- [ ] Add HCL with five Docker nodes and deterministic CyberField IP placeholders.
- [ ] Add idempotent initialization playbook and Records API.
- [ ] Add service and network verification checks.
- [ ] Add Vulhub attribution and operator README.
- [ ] Run bundle resolve validation through the existing CLI or tests.

### Task 4: Pilot Competition Config

**Files:**
- Create: `competitions/campus-records-pilot/competition.yaml`
- Create: `competitions/campus-records-pilot/scoring.yaml`

**Interfaces:**
- Consumes: Scenario revision ID produced by publishing `scenarios/campus-records`.
- Produces: documented pilot shape for one team, one challenge, one exclusive Sandbox.

- [ ] Add competition shape with placeholder-free IDs.
- [ ] Add scoring weights matching the design.
- [ ] Document that scoring is external/manual in this milestone.
- [ ] Run YAML parse checks.

### Task 5: Verification Gate

**Files:**
- Modify tests only if required by local validation output.

**Interfaces:**
- Consumes: all earlier tasks.
- Produces: static confidence before real Sysbox deployment.

- [ ] Run focused Go tests for catalog and httpapi.
- [ ] Run Scenario bundle validation for `scenarios/campus-records`.
- [ ] Run `go test ./internal/catalog ./internal/transport/httpapi ./scripts/validate-openapi -count=1`.
- [ ] Run `git diff --check`.
- [ ] Report remaining real-deployment prerequisites.
