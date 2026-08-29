# Tetragon Observation MVP

CyberField integrates Tetragon as an external observation source. CyberField
does not store raw Tetragon events. It stores bounded metadata and an external
reference that points operators to the event system.

## Responsibility boundary

- Tetragon collects raw process, syscall, and container runtime events.
- Tetragon or the downstream log platform stores and searches raw events.
- CyberField records `competition_id`, `team_id`, `challenge_id`,
  `assignment_id`, `sandbox_id`, `generation`, source health, correlation ID,
  and external reference.

## Compose deployment

Start the optional observation profile:

```bash
CYBERFIELD_OBSERVATION_ENABLED=true \
docker compose -f deploy/compose/compose.yaml --profile observation --profile control-plane up -d
```

The bundled Tetragon service writes JSON events to the named volume
`cyberfield-prod-tetragon-logs`:

```bash
docker compose -f deploy/compose/compose.yaml --profile observation logs -f tetragon
docker run --rm -v cyberfield-prod-tetragon-logs:/logs busybox tail -f /logs/tetragon.log
```

The default image is configurable:

```bash
CYBERFIELD_OBSERVATION_IMAGE=quay.io/cilium/tetragon:v1.7.0
```

## External references

By default, CyberField creates references like:

```text
tetragon://sandbox/<sandbox_id>?generation=<generation>&assignment=<assignment_id>
```

For production, point the reference at the real log platform:

```bash
CYBERFIELD_OBSERVATION_EXTERNAL_REF_TEMPLATE='https://logs.example/tetragon?sandbox={{ sandbox_id }}&generation={{ generation }}&assignment={{ assignment_id }}'
```

Supported placeholders:

- `{{ competition_id }}`
- `{{ team_id }}`
- `{{ challenge_id }}`
- `{{ assignment_id }}`
- `{{ sandbox_id }}`
- `{{ generation }}`

## Scenario declaration

Scenario bundles declare observation sources in `observation/manifest.yaml`:

```yaml
version: 1
sources:
  - id: tetragon-host
    type: tetragon
    mode: host_agent
    scope: sandbox
    required: false
    external_ref_template: "tetragon://sandbox/{{ sandbox_id }}?generation={{ generation }}&assignment={{ assignment_id }}"
```

`required: false` means Tetragon readiness does not block Sandbox readiness in
this MVP.

## API

Admin can inspect assignment observation references:

```http
GET /v1/admin/assignments/{assignment}/observations
Authorization: Bearer <admin-token>
```

Room snapshots include bounded observation refs but do not include raw event
payloads.

## Operator-side event query

CyberField does not ingest Tetragon raw events. Operators can build a temporary
container mapping from CyberField and Sysbox APIs, then use that mapping to
filter an external Tetragon JSONL file.

Build the mapping for one assignment:

```bash
export CYBERFIELD_API_URL=http://127.0.0.1:9880
export CYBERFIELD_ADMIN_TOKEN=<admin-token>
export CYBERFIELD_SYSBOX_URL=http://127.0.0.1:8080
export CYBERFIELD_SYSBOX_TOKEN=<sysbox-token>

tests/harness/observation/tetragon-map.sh \
  --assignment <assignment-id> > mapping.json
```

Filter all matching events:

```bash
tests/harness/observation/tetragon-query.sh \
  --mapping mapping.json \
  --events tetragon.jsonl
```

Filter one node:

```bash
tests/harness/observation/tetragon-query.sh \
  --mapping mapping.json \
  --events tetragon.jsonl \
  --node portal
```

Each matched event is emitted as JSONL with a small `cyberfield` annotation:

```json
{"cyberfield":{"sandbox_id":"sandbox-a","generation":3,"topology":"cf-sandbox-a-g3","node_id":"portal","container_id":"abc123"}}
```

The mapping file is derived data. It can be regenerated and should not be
treated as the source of truth.

## Pilot gate

Observation validation is part of the unified pilot gate:

```bash
make pilot-observation-e2e
make pilot-gate
```

The gate always verifies that assignment observation metadata is available and
bounded through CyberField APIs. To additionally prove that external Tetragon
events can be correlated back to CyberField nodes, provide a JSONL event file:

```bash
CYBERFIELD_OBSERVATION_EVENTS=/path/to/tetragon.jsonl \
make pilot-observation-e2e
```

Optionally pin the validation to one assignment:

```bash
CYBERFIELD_OBSERVATION_ASSIGNMENT_ID=<assignment-id> \
CYBERFIELD_OBSERVATION_EVENTS=/path/to/tetragon.jsonl \
make pilot-observation-e2e
```
