-- Identity: the tables that answer "who is calling", and the log of what they
-- did. 001 declared users and api_keys; this migration makes them usable and
-- adds what a session, a team and an audit trail need.
--
-- Additive only. The migrator checksums applied files, so nothing here edits
-- 001, and no statement drops anything.

-- Sessions were missing entirely: 001 could store a person but not the fact
-- that they had logged in.
ALTER TABLE users ADD COLUMN IF NOT EXISTS
    scope_mode TEXT NOT NULL DEFAULT 'all' CHECK (scope_mode IN ('all', 'teams'));
ALTER TABLE users ADD COLUMN IF NOT EXISTS last_login_at TIMESTAMPTZ;
ALTER TABLE users ADD COLUMN IF NOT EXISTS failed_login_count INTEGER NOT NULL DEFAULT 0;
ALTER TABLE users ADD COLUMN IF NOT EXISTS locked_until TIMESTAMPTZ;
ALTER TABLE users ADD COLUMN IF NOT EXISTS timezone TEXT NOT NULL DEFAULT 'UTC';
ALTER TABLE users ADD COLUMN IF NOT EXISTS locale TEXT NOT NULL DEFAULT 'en';
ALTER TABLE users ADD COLUMN IF NOT EXISTS created_by BIGINT REFERENCES users (id) ON DELETE SET NULL;

-- Emails are matched case-insensitively at the store, and stored lower-cased.
-- The index makes that lookup the one the login path can afford to do on every
-- attempt, successful or not.
CREATE INDEX IF NOT EXISTS idx_users_email_lower ON users (lower(email));

-- Only the SHA-256 of the session token is stored. The plaintext lives in the
-- cookie and nowhere else, so a dump of this table does not let its holder in.
CREATE TABLE IF NOT EXISTS sessions (
    id           BIGSERIAL PRIMARY KEY,
    user_id      BIGINT      NOT NULL REFERENCES users (id) ON DELETE CASCADE,
    token_hash   TEXT        NOT NULL UNIQUE,
    user_agent   TEXT        NOT NULL DEFAULT '',
    ip           TEXT        NOT NULL DEFAULT '',
    created_at   TIMESTAMPTZ NOT NULL DEFAULT now(),
    -- Written at most once a minute. Touching it on every request would turn a
    -- read-mostly API into a write-per-request one.
    last_seen_at TIMESTAMPTZ NOT NULL DEFAULT now(),
    expires_at   TIMESTAMPTZ NOT NULL,
    revoked_at   TIMESTAMPTZ
);
CREATE INDEX IF NOT EXISTS idx_sessions_user ON sessions (user_id, expires_at DESC);
-- The sweeper deletes by expiry, and every login reads by expiry.
CREATE INDEX IF NOT EXISTS idx_sessions_expires ON sessions (expires_at);

CREATE TABLE IF NOT EXISTS invitations (
    id          BIGSERIAL PRIMARY KEY,
    email       TEXT        NOT NULL,
    role        TEXT        NOT NULL DEFAULT 'viewer'
                CHECK (role IN ('owner', 'admin', 'editor', 'viewer')),
    token_hash  TEXT        NOT NULL UNIQUE,
    invited_by  BIGINT      REFERENCES users (id) ON DELETE SET NULL,
    expires_at  TIMESTAMPTZ NOT NULL,
    accepted_at TIMESTAMPTZ,
    created_at  TIMESTAMPTZ NOT NULL DEFAULT now()
);
CREATE INDEX IF NOT EXISTS idx_invitations_email ON invitations (lower(email));

CREATE TABLE IF NOT EXISTS teams (
    id          BIGSERIAL PRIMARY KEY,
    name        TEXT        NOT NULL,
    slug        TEXT        NOT NULL UNIQUE,
    description TEXT        NOT NULL DEFAULT '',
    created_at  TIMESTAMPTZ NOT NULL DEFAULT now()
);

CREATE TABLE IF NOT EXISTS team_members (
    team_id   BIGINT      NOT NULL REFERENCES teams (id) ON DELETE CASCADE,
    user_id   BIGINT      NOT NULL REFERENCES users (id) ON DELETE CASCADE,
    joined_at TIMESTAMPTZ NOT NULL DEFAULT now(),
    PRIMARY KEY (team_id, user_id)
);
CREATE INDEX IF NOT EXISTS idx_team_members_user ON team_members (user_id);

-- What a team may see. A user under scope_mode 'teams' sees the union of these
-- rows across their teams, and nothing else.
CREATE TABLE IF NOT EXISTS team_services (
    team_id        BIGINT NOT NULL REFERENCES teams (id) ON DELETE CASCADE,
    service_name   TEXT   NOT NULL,
    deployment_env TEXT   NOT NULL DEFAULT 'production',
    PRIMARY KEY (team_id, service_name, deployment_env)
);

-- One row per mutating request, written by middleware rather than by handlers:
-- an audit trail assembled by remembering to call a function is one with holes.
CREATE TABLE IF NOT EXISTS audit_log (
    id               BIGSERIAL PRIMARY KEY,
    actor_user_id    BIGINT      REFERENCES users (id) ON DELETE SET NULL,
    actor_api_key_id BIGINT      REFERENCES api_keys (id) ON DELETE SET NULL,
    -- Kept as text as well as a reference, so a deleted user's actions still
    -- say who took them. This is the reason the foreign keys above are SET
    -- NULL rather than CASCADE.
    actor_label      TEXT        NOT NULL DEFAULT '',
    action           TEXT        NOT NULL,
    target_kind      TEXT        NOT NULL DEFAULT '',
    target_id        TEXT        NOT NULL DEFAULT '',
    status_code      INTEGER     NOT NULL DEFAULT 0,
    ip               TEXT        NOT NULL DEFAULT '',
    user_agent       TEXT        NOT NULL DEFAULT '',
    metadata         JSONB       NOT NULL DEFAULT '{}'::jsonb,
    occurred_at      TIMESTAMPTZ NOT NULL DEFAULT now()
);
-- The two questions anyone asks of an audit log: what happened recently, and
-- what did this person do.
CREATE INDEX IF NOT EXISTS idx_audit_time ON audit_log (occurred_at DESC);
CREATE INDEX IF NOT EXISTS idx_audit_actor_time ON audit_log (actor_user_id, occurred_at DESC);

-- Instance settings that an operator changes at runtime and that would
-- otherwise need a restart to take effect.
CREATE TABLE IF NOT EXISTS settings (
    key        TEXT        PRIMARY KEY,
    value      JSONB       NOT NULL DEFAULT '{}'::jsonb,
    updated_by BIGINT      REFERENCES users (id) ON DELETE SET NULL,
    updated_at TIMESTAMPTZ NOT NULL DEFAULT now()
);

-- 001 defaults api_keys.scopes to '{ingest}'. Read keys are the common case
-- once quick setup exists, so the column keeps its default but gains an index
-- for the revocation list, which is read by prefix.
CREATE INDEX IF NOT EXISTS idx_api_keys_prefix ON api_keys (key_prefix);
