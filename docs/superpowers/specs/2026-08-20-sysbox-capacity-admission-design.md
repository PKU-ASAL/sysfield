# Sysbox Capacity Admission Design

**Status:** Approved on 2026-08-20 for the two-Team pilot.

## Goal

Allow the 8-core pilot host to admit four exclusive Sandboxes containing 26
mostly idle nodes without weakening default capacity checks or moving Sysbox
policy into CyberField.

## Design

Sysbox owns a server-side `api.evaluation.cpu_overcommit_ratio` setting. Its
default is `1`; values from `1` through `16` are accepted. Evaluation compares
requested vCPU with `physical_cpu * ratio`, while returning physical CPU, the
configured ratio, and effective vCPU in its evidence. Memory and disk are never
overcommitted by this setting.

An OCI image reference is pullable and does not count as a required pre-cached
artifact. Rootfs, qcow2, kernel, and other non-OCI artifacts continue to count.
Missing required local artifacts therefore remain fail-closed.

CyberField persists and uses Sysbox's effective CPU capacity. It does not turn
an indeterminate Sysbox response into Ready. The production Compose deployment
sets the ratio explicitly to `4`; deployments that omit it remain strict 1:1.

## Recovery And Observability

The policy is stateless and reapplied after API restart from configuration.
Infrastructure evidence is revision-, digest-, Agent-, and expiry-bound and
records the overcommit ratio. Diagnostics must never include credentials or
artifact contents.

## Verification

Unit tests cover defaults, bounds, environment override, CPU admission, audit
fields, and OCI artifact classification. The real four-Sandbox gate must then
prove all 26 nodes Ready together, followed by full lifecycle cleanup.
