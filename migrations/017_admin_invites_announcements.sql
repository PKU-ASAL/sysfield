-- 017_admin_invites_announcements.sql
CREATE TABLE admin_invites (
 student_id TEXT PRIMARY KEY REFERENCES users(student_id) ON DELETE CASCADE,
 invited_by TEXT NOT NULL REFERENCES users(student_id),
 status TEXT NOT NULL DEFAULT 'pending' CHECK (status IN ('pending','accepted','revoked')),
 created_at TIMESTAMPTZ NOT NULL DEFAULT now(), accepted_at TIMESTAMPTZ, revoked_at TIMESTAMPTZ
);
CREATE TABLE campaign_announcements (
 id BIGSERIAL PRIMARY KEY,
 campaign_id TEXT NOT NULL REFERENCES campaigns(id) ON DELETE CASCADE,
 title TEXT NOT NULL CHECK (length(title) BETWEEN 1 AND 200),
 content TEXT NOT NULL CHECK (length(content) BETWEEN 1 AND 20000),
 author_student_id TEXT NOT NULL REFERENCES users(student_id),
 published_at TIMESTAMPTZ NOT NULL DEFAULT now(),
 updated_at TIMESTAMPTZ NOT NULL DEFAULT now(),
 pinned BOOLEAN NOT NULL DEFAULT false,
 archived_at TIMESTAMPTZ
);
CREATE INDEX campaign_announcements_visible_idx ON campaign_announcements(campaign_id,pinned DESC,published_at DESC) WHERE archived_at IS NULL;
