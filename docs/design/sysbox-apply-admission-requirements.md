# Sysbox Apply admission: prerequisite for resource execution rollout

This is an acceptance requirement for the **public Sysbox protocol**, not a
proposal to move topology execution into CyberField. R1 reproduced that current
Apply may reuse a run ID after completion and start a new execution. Therefore
an HTTP response lost around admission cannot be recovered as an immutable
attempt merely by repeating the payload or looking up that ID.

The CyberField R6 experimental scheduler rejects Apply/Create/Rebuild instead
of guessing. Production startup rejects resource execution mode entirely, so
this limitation cannot silently disable new assignments in an active contest.
Default legacy execution is unchanged.

## Required observable properties

1. Client-generated stable operation identity, persisted before submission;
   scope includes topology and operation type, not only payload content.
2. Replaying the same identity/payload after admission, completion or API restart
   returns the original execution receipt and never starts another attempt.
3. Reusing an identity with changed revision, input digest or execution options
   returns an explicit conflict. Sensitive values are not logged or stored in
   the receipt/operation journal in plaintext.
4. Immutable attempt identity remains queryable after terminal completion; a
   later intentional retry uses a new identity and cannot overwrite old results.
5. Lookup/store failure is distinguishable from a confirmed unknown identity,
   or replay reliably resolves ambiguity without starting a conflicting run.
6. Retention and coordinated backup/restore semantics are explicit and cover
   the period CyberField may retain unresolved operations.
7. Conflicting topology operations are serialized or explicitly fenced. A
   previously accepted Destroy cannot remove resources from a newer Apply.

## Protocol acceptance scenarios

- Drop the first successful HTTP receipt and retry the original identity.
- Restart API between request admission and response persistence.
- Replay after the first run becomes done/failed/cancelled.
- Submit two conflicting payloads concurrently under the same identity.
- Run two API processes over the supported durable backend.
- Interrupt the backend during lookup and recover; do not convert uncertainty
  into confirmed nonexistence.
- Restore an API backup containing an unresolved operation, then replay it.
- Deliver a late destroy completion while a newer desired intent is queued;
  ensure no new resources are destroyed.

Use a pinned build/version and the actual persistence backend. API ledger tests
with a fake agent are necessary but cannot prove provider-side fencing; the last
scenario requires an isolated real runtime experiment.

## Scope of this repository batch

No Sysbox source or deployment is changed. These requirements must be resolved
in its repository and published as a verified dependency before enabling R6.
Then CyberField needs an Apply port, durable Apply admission/unknown state,
verified absent-topology cleanup handoff,
integration with the operation journal and R7 modern-mode E2E. Removing only the
startup check is explicitly insufficient.
