-- The control plane's own record of which execution hosts exist. Before this, the registry was four environment
-- variables read once at start-up, so adding or stopping a worker meant recreating api and gateway, and nothing
-- recorded who changed what or why.
--
-- Rows are never deleted and a retired worker never comes back: placement history, release evidence and audit
-- point at the name. Tokens are stored encrypted (one AEAD blob, name as associated data) with a key derived
-- from SYSFIELD_MASTER_KEY, because the control plane has to present them to the worker.
CREATE TABLE workers (
    name             text PRIMARY KEY CHECK (name ~ '^[A-Za-z0-9][A-Za-z0-9_-]{0,62}$'),
    state            text NOT NULL CHECK (state IN ('pending','active','cordoned','retired')),
    capacity         integer NOT NULL DEFAULT 0 CHECK (capacity >= 0),
    sysbox_url       text NOT NULL UNIQUE,
    gateway_id       text NOT NULL UNIQUE,
    gateway_url      text NOT NULL,
    observation_url  text,
    inventory_url    text NOT NULL,
    secrets          bytea NOT NULL,
    state_reason     text NOT NULL DEFAULT '',
    state_changed_by text NOT NULL,
    state_changed_at timestamptz NOT NULL DEFAULT clock_timestamp(),
    created_by       text NOT NULL,
    created_at       timestamptz NOT NULL DEFAULT clock_timestamp(),
    version          integer NOT NULL DEFAULT 1
);

-- One counter that moves whenever the registry changes, so api and gateway can tell cheaply whether to reload.
CREATE TABLE worker_registry_epoch (
    singleton boolean PRIMARY KEY DEFAULT true CHECK (singleton),
    epoch     bigint NOT NULL
);
INSERT INTO worker_registry_epoch(epoch) VALUES (0);

CREATE FUNCTION workers_bump_epoch() RETURNS trigger LANGUAGE plpgsql AS $$
BEGIN
    UPDATE worker_registry_epoch SET epoch = epoch + 1;
    RETURN NULL;
END $$;
CREATE TRIGGER workers_epoch AFTER INSERT OR UPDATE OR DELETE ON workers
    FOR EACH STATEMENT EXECUTE FUNCTION workers_bump_epoch();

CREATE FUNCTION workers_guard() RETURNS trigger LANGUAGE plpgsql AS $$
BEGIN
    IF TG_OP = 'DELETE' THEN
        RAISE EXCEPTION 'workers are never deleted';
    END IF;
    IF OLD.state = 'retired' AND (NEW.state <> 'retired' OR NEW.name <> OLD.name) THEN
        RAISE EXCEPTION 'a retired worker is final';
    END IF;
    IF NEW.name <> OLD.name THEN
        RAISE EXCEPTION 'a worker cannot be renamed';
    END IF;
    RETURN NEW;
END $$;
CREATE TRIGGER workers_guard_update BEFORE UPDATE OR DELETE ON workers
    FOR EACH ROW EXECUTE FUNCTION workers_guard();
