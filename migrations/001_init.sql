-- 001_init.sql
--
-- Initial schema for the tables enumerated in docs/architecture.md 第六节.
-- Migrations only ever append (docs/architecture.md 第六节, 第八节): this
-- file, once applied anywhere, must never be edited again. Its sha256 is
-- pinned in internal/adapter/postgres/migrate.go and a test
-- (internal/adapter/postgres/migrate_test.go) fails the build the moment the
-- bytes on disk stop matching that pin.

-- scenarios: a published, immutable scenario revision (docs/architecture.md
-- 第二节 Scenario — "无（不可变）"). Nothing ever updates a row here, which is
-- exactly why campaign_scenarios below is allowed to reference it: the
-- referenced row can never move under a frozen campaign's feet.
CREATE TABLE scenarios (
    revision_id  TEXT PRIMARY KEY,
    digest       TEXT NOT NULL,
    bundle_ref   TEXT NOT NULL,
    published_at TIMESTAMPTZ NOT NULL,
    metadata     JSONB NOT NULL DEFAULT '{}'::jsonb
);

-- campaigns: the state machine of D3. "是否全部就绪" is deliberately not a
-- column here — it is a query over assignments, never a field anyone writes.
CREATE TABLE campaigns (
    id              TEXT PRIMARY KEY,
    name            TEXT NOT NULL,
    state           TEXT NOT NULL
        CHECK (state IN ('draft', 'committed', 'open', 'closed', 'archived', 'discarded')),
    window_open_at  TIMESTAMPTZ NOT NULL,
    window_close_at TIMESTAMPTZ NOT NULL,
    version         BIGINT NOT NULL DEFAULT 1
);

-- campaign_teams: a frozen snapshot taken when the campaign commits (D4), not
-- a foreign key into a mutable "teams" table — no such table exists in this
-- schema, because Team (docs/architecture.md 第二节) carries no lifecycle of
-- its own beyond an identity: "参赛身份单位...无（标识）". This table is
-- therefore the only record of a team's name as it was at commit time;
-- renaming a team afterward must never be visible to an already-frozen
-- campaign, so the name is copied here once and never looked up elsewhere.
CREATE TABLE campaign_teams (
    campaign_id TEXT NOT NULL REFERENCES campaigns (id),
    team_id     TEXT NOT NULL,
    name        TEXT NOT NULL,
    PRIMARY KEY (campaign_id, team_id)
);

-- campaign_scenarios: likewise a frozen snapshot — which published scenario
-- revisions this campaign committed to, and in what order to present them.
-- Unlike campaign_teams, it may safely carry a foreign key to
-- scenarios(revision_id): scenarios are immutable once published, so the
-- referenced row can never change out from under this snapshot the way a
-- mutable table's row could.
CREATE TABLE campaign_scenarios (
    campaign_id  TEXT NOT NULL REFERENCES campaigns (id),
    revision_id  TEXT NOT NULL REFERENCES scenarios (revision_id),
    display_name TEXT NOT NULL,
    ordinal      INTEGER NOT NULL,
    PRIMARY KEY (campaign_id, revision_id)
);

-- assignments: the system's one entity with a lifecycle (D1). It carries the
-- expected state, written once at commit, and the terminal outcome, written
-- once by the reconciler.
--
-- It deliberately has NO phase or stage column: readiness is projected from
-- sysbox's own status.conditions[] on every read, never stored here. Storing
-- it would grow back exactly the three-layer shadow state machine
-- docs/architecture.md's 学费清单 paid for once already. Enforced by
-- tests/architecture/schema_test.go, which inspects this file's text
-- directly rather than trusting Go code to stay honest about it.
--
-- The foreign keys tie an assignment to the campaign's frozen roster
-- (campaign_teams, campaign_scenarios), not to any table that could change
-- after commit.
CREATE TABLE assignments (
    id                TEXT PRIMARY KEY,
    campaign_id       TEXT NOT NULL,
    team_id           TEXT NOT NULL,
    revision_id       TEXT NOT NULL,
    topology_name     TEXT NOT NULL UNIQUE,
    inputs_digest     TEXT NOT NULL,
    ready_deadline_at TIMESTAMPTZ NOT NULL,

    outcome           TEXT
        CHECK (outcome IS NULL OR outcome IN ('ready', 'failed', 'destroyed')),
    failure_class     TEXT,
    failure_message   TEXT,
    generation        INTEGER NOT NULL DEFAULT 0,
    version           BIGINT NOT NULL DEFAULT 1,

    FOREIGN KEY (campaign_id, team_id) REFERENCES campaign_teams (campaign_id, team_id),
    FOREIGN KEY (campaign_id, revision_id) REFERENCES campaign_scenarios (campaign_id, revision_id)
);

CREATE INDEX assignments_campaign_id_idx ON assignments (campaign_id);

-- assignment_events: the append-only event ledger of docs/architecture.md
-- 第三节. There is no updated_at column and nothing in this schema, or in
-- internal/adapter/postgres's Go API, ever issues an UPDATE against this
-- table — the store exposes Append and nothing else.
--
-- "conditions" must be present whenever to_phase = 'failed': the historical
-- ten-hour stall this constraint guards against left failure_class and
-- failure_message both NULL with zero worker log lines, and nobody could say
-- why. "observed" distinguishes "sysbox reported nothing at all" (false) from
-- "sysbox reported an empty condition list" (true, conditions = '[]') — see
-- internal/app/reconcile/event.go's Event.Observed doc.
CREATE TABLE assignment_events (
    id            BIGSERIAL PRIMARY KEY,
    assignment_id TEXT NOT NULL REFERENCES assignments (id),
    occurred_at   TIMESTAMPTZ NOT NULL,
    actor         TEXT NOT NULL,
    from_phase    TEXT NOT NULL,
    to_phase      TEXT NOT NULL,
    reason        TEXT NOT NULL,
    message       TEXT NOT NULL DEFAULT '',
    observed      BOOLEAN NOT NULL,
    conditions    JSONB,

    CHECK (to_phase <> 'failed' OR conditions IS NOT NULL)
);

CREATE INDEX assignment_events_assignment_id_idx ON assignment_events (assignment_id, occurred_at);

-- canaries: HMAC digests only, per docs/architecture.md 第四节 — plaintext
-- flag values never land in this table or anywhere else in storage.
CREATE TABLE canaries (
    assignment_id TEXT NOT NULL REFERENCES assignments (id),
    key           TEXT NOT NULL,
    digest        TEXT NOT NULL,
    PRIMARY KEY (assignment_id, key)
);

-- access_leases: CyberField holds the lease record and a revocation intent
-- only; gateway owns the actual WireGuard/nftables state.
CREATE TABLE access_leases (
    assignment_id    TEXT NOT NULL REFERENCES assignments (id),
    gateway_lease_id TEXT NOT NULL,
    granted_at       TIMESTAMPTZ NOT NULL,
    revoked_at       TIMESTAMPTZ,
    PRIMARY KEY (assignment_id, gateway_lease_id)
);

-- observations: bounded metadata and an external reference only — never raw
-- Tetragon events.
CREATE TABLE observations (
    id            BIGSERIAL PRIMARY KEY,
    assignment_id TEXT NOT NULL REFERENCES assignments (id),
    source        TEXT NOT NULL,
    external_ref  TEXT NOT NULL,
    occurred_at   TIMESTAMPTZ NOT NULL,
    metadata      JSONB NOT NULL DEFAULT '{}'::jsonb
);

CREATE INDEX observations_assignment_id_idx ON observations (assignment_id);
