ALTER TABLE users ADD COLUMN status text NOT NULL DEFAULT 'pending'
    CONSTRAINT users_status_check CHECK (status IN ('pending', 'approved', 'suspended'));

UPDATE users SET status='approved' WHERE role IN ('admin', 'super_admin');

CREATE TABLE user_status_events (
    id bigint GENERATED ALWAYS AS IDENTITY PRIMARY KEY,
    user_id uuid NOT NULL REFERENCES users(id),
    actor_user_id uuid NOT NULL REFERENCES users(id),
    from_status text NOT NULL,
    to_status text NOT NULL,
    occurred_at timestamptz NOT NULL DEFAULT now()
);

CREATE INDEX user_status_events_user_id_idx ON user_status_events(user_id, occurred_at);
