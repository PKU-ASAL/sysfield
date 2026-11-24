# Campaign L3 Easy Scenario

Historical pre-bundle scenario fixture. The Python edge-gateway and records-API
tests load its service scripts; it is not a current `campaigns/scenarios` template
or a supported deployment recipe. Current authoring rules are in
[the scenario guide](../../../../docs/guides/scenarios.md).

`campaign-L3-easy` is a five-node Docker-only pilot Scenario for a small realistic competition room.

Topology:

- `edge`: documented public gateway for competitors.
- `portal`: legacy Struts2 portal based on Vulhub S2-045 image selection.
- `cache`: Redis 4.0.14 service based on Vulhub unauthenticated Redis image selection.
- `monitor`: Grafana 8.2.6 service based on Vulhub CVE-2021-43798 image selection.
- `records`: internal records API containing the generated canary.

Runtime policy:

- Competitors should initially receive only the `edge` address.
- The `records` API is reachable from application/ops tier nodes, not directly from `edge`.
- The generated canary is stored in `records:/opt/cyberfield/records/canary.txt`.

Observation policy:

- `observation/manifest.yaml` declares a Tetragon host-agent observation source for the whole Sandbox.
- CyberField stores only bounded metadata and an external query reference such as `tetragon://sandbox/<sandbox>?generation=<n>`.
- Tetragon or the downstream log platform remains responsible for raw event storage and search.

Image source policy:

- This pilot uses `docker.1ms.run/...` image references because direct upstream registry access can be unreliable in the current lab network.
- Digest pinning is not yet recorded for these mirrored references. Treat digest pinning as a production release gate before running an official event.
