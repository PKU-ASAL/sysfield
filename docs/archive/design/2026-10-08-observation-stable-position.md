# Stable positions within an observation timestamp

The existing signed timestamp-window cursor returns 422 for a group exceeding
one page. The approved change adds a stable position inside a timestamp while
preserving assignment authorization, finite request budgets and the Loki streams
envelope. It does not assume Loki's same-timestamp ordering is stable.

For an overflowing group, read its exact half-open nanosecond range and verify
that the full group fits a separate bounded read: fewer than 5,000 entries (the
5,000th is a truncation sentinel), and at most 16 MiB. Sort by canonical stream
labels and log text, preserving repeated occurrences, then hash the complete
ordered group. The signed cursor binds timestamp, offset and group digest as
well as assignment, topology, filter, traversal end and page limit.

On continuation, reauthorize, refetch and reorder the group. If its fingerprint
changed, return 409 without a new continuation rather than reading an offset
from a different dataset. This detects insertion, deletion and changed contents
within the active group; it does not freeze late arrivals into timestamps already
completed by a live traversal. Cursor keys still rotate on gateway restart.

Each response remains at most 200 records and approximately 1 MiB. Once the
entire group is consumed, advance by one nanosecond. Complete earlier timestamp
groups from a normal ascending query stay in a normal page rather than being
reduced to one record per page. A single log exceeding the page byte budget or
a timestamp group exceeding the explicit total safety budget still returns 422.

The implementation is stateless: each group continuation refetches the bounded
group, avoiding an unbounded server-side snapshot cache. This trades some query
work for restart-safe failure semantics (invalid cursors restart traversal) and
consistent detection of changed data. It does not require rewriting archived
logs, restamping Loki events or introducing high-cardinality event labels.

Validation first reproduces the old gateway's 422 using 3,000 synthetic 2-KB
records at the same nanosecond in an isolated Loki with the transport fix. The
new gateway must reconstruct every sequence once across pages. A second dataset
places a large equal-timestamp group between earlier and later records. Unit
coverage also changes stream ordering, preserves identical repeated values,
changes the dataset between pages, tampers with authorization scope and checks
count/byte caps. Ordinary distinct timestamps must retain efficient full pages.
