# Resumable canonical observation export

Use `GET /v1/assignments/{assignment_id}/observations/export` to retrieve the
committed canonical archive independently of Loki. It uses the same assignment
read authorization as observation queries. Each continuation reauthorizes the
current generation; a cursor cannot be used for a different assignment/topology.
No arbitrary path or LogQL is accepted.

The first request freezes a manifest prefix: segment sequence, the final segment's
committed byte watermark and a digest of that normalized metadata. Subsequent
appends are not part of the export. A continuation stores segment and byte offset,
so thousands of events at one timestamp do not require loading an entire timestamp
group. The metadata digest does not detect malicious in-place content rewriting;
the archive remains trusted append-only evidence. Missing/truncated/changed
metadata is an explicit error. Historical random segments without a supported
manifest return409; a missing archive returns404, not a successful empty export.

Responses are `application/x-ndjson`. Each event envelope has `type=event`,
`event_id`, `sequence`, `offset` and the raw `event` object. A final envelope has
`type=checkpoint`, `count`, `snapshot`, `complete`, and `next_cursor` when needed.
**A complete checkpoint frame confirms only the current chunk.** Its
`complete=true` confirms the entire snapshot; `complete=false` means follow
`next_cursor`. EOF or a network error without a final checkpoint is not success.
Retry the last confirmed cursor; previously received unconfirmed bytes can repeat.

The chunk target is8MiB of raw event JSON and at most4096records. A valid single
record may occupy its own chunk up to the archive's64MiB record bound. Envelope
metadata adds bounded overhead. The gateway uses a30-second post-authorization
context and write deadline, and holds only one bounded record at a time. The
archive mount is read-only. Since source evidence is owner-only, this gateway
container uses UID0 with all capabilities dropped and no-new-privileges; it has
no Docker/proc mount or writable archive. Client and adapter path checks reject
cross-topology paths and symlinks.

## CLI

```sh
python3 scripts/observation_export.py \
  --base-url https://agentfield.pku.edu.cn \
  --assignment assign-example \
  --token-file /private/path/to/assignment-read-token \
  --output /private/path/to/export
```

The token file must contain a credential authorized to read that assignment.
The CLI never prints it or accepts redirects. It writes private numbered NDJSON
chunks, fsyncs each completed chunk and atomically publishes it only after checking
the final checkpoint, record count, snapshot identity and monotonic positions.
The output parent directory must already exist. Its new child directory and metadata are synced before requests begin. Run the same command to resume: completed chunks are verified locally, then the
last cursor is reused. A failed partial chunk is removed; completed chunks remain.
A stale partial from an unclean process kill causes a safe refusal: inspect and
remove only that incomplete `.partial` file before resuming. Gateway restart
invalidates cursors; start a new output directory for a new traversal in that case.

Each chunk file includes its checkpoint envelope, rather than silently stripping
the integrity boundary. Consumers should select `type=event` records when reading
events and retain the checkpoint for resumability. Interrupted streams and count
mismatches are covered by a real HTTP client recovery test.

## Acceptance

Real private-daemon acceptance passed in63.48seconds: Loki was stopped, a new
controlled marker reached the canonical archive, and the actual authenticated
gateway exported 3644 records across 1 chunks with stable snapshot and positions.
The marker was present and another team's credentials received403. Loki was
restored before campaign archival and authoritative cleanup. Evidence is in
`evidence/2026-10-08-archive-export.json`.

Separate real HTTP/filesystem regressions use the canonical writer to export
6,000 equal-timestamp records totaling over16MiB, confirm complete reconstruction
across chunks, exclude later appends, and verify9MiB single-record handling,
64MiB safety rejection, cursor scope/generation changes and interrupted writes
without checkpoints. These large fixtures replace authentication, unlike the
real isolated stack acceptance above. Full Go/race/vet and Python362passed/3skipped
completed for the final candidate. No claim of unlimited per-record size or
legacy random-file snapshot support is made.
