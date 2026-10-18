# Observation maintenance queue implementation

Added migration 023 catalog/task tables and PostgreSQL Store methods. Claim uses SKIP LOCKED with owner/lease fencing; enqueue is idempotent; failures use durable backoff; catalog updates cannot regress verified states. Integration tests cover duplicate catalog/task writes, concurrent single winner, stale owner rejection, retry after advancing backoff, and completed task invisibility. No worker or external side effect is enabled in this stage.

Final validation: PostgreSQL integration (including token fencing and immutable catalog), full Go suite, `make check`, Python 405 passed/3 skipped. No worker, compression, upload or reclamation is started by this stage.
