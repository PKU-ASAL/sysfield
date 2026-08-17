# CyberField Production Architecture Design

## Goal

Strengthen CyberField for repeatable Docker Compose deployment, restart recovery,
idempotent network operations, concurrent Runner access, and future multi-host
deployment without coupling the core model to Sysbox or a specific transport.

## Architecture

CyberField remains a modular Go monolith with three deployable processes:

- `cyberfield-api`: authentication, authorization, resource APIs, and audit;
- `cyberfield-worker`: River durable jobs and application workflows;
- `cyberfield-ingress-agent`: the only privileged process, managing host WireGuard,
  routes, forwarding, and nftables.

Business domains are organized by capability: Sandbox, Access, Competition,
Network, Profile, and Observation. Each domain owns its state transitions and
application services. External systems are reached only through ports and
adapters. API handlers and River jobs do not execute network commands or embed
business rules.

## Deployment

Docker Compose deploys PostgreSQL, API, Worker, and one Ingress Agent for the
single-host milestone. Sysbox remains a host prerequisite; Compose validates its
health and prevents the Worker from processing provisioning jobs until it is
available. A future multi-host deployment runs one Agent per host and routes
desired operations through authenticated Agent RPC while retaining the same
application interfaces.

## Reliability Contracts

- Every provider and network mutation is idempotent and has an observe/readiness
  operation.
- Startup dependencies use active health checks, bounded retries, and diagnostic
  errors; fixed sleeps are not readiness guarantees.
- Agent startup reconciles the desired gateway state and removes only CyberField
  owned resources.
- Worker restart resumes persisted River jobs and reconciles pending operations.
- Lease and Sandbox generation identifiers fence late apply/revoke operations.
- Concurrent Runner requests are serialized by database uniqueness and explicit
  state transitions.

## Verification

The release gate covers unit tests, race tests, Compose configuration checks,
Sysbox prerequisite checks, Agent restart recovery, injected command failures,
concurrent Runner access, cross-Sandbox isolation, and resource residue checks.
