-- Dashboards somebody built from charts of their own choosing. The panels
-- are what to draw (a service's requests, a metric by name), never the data,
-- so a JSONB list is enough and changes shape without a migration.
--
-- A dashboard belongs to one person and goes with their account; shared ones
-- are read by everyone signed in and changed only by their owner (or an
-- administrator, who may delete one left behind).

CREATE TABLE IF NOT EXISTS dashboards (
    id            BIGSERIAL   PRIMARY KEY,
    owner_user_id BIGINT      NOT NULL REFERENCES users (id) ON DELETE CASCADE,
    name          TEXT        NOT NULL,
    panels        JSONB       NOT NULL DEFAULT '[]',
    shared        BOOLEAN     NOT NULL DEFAULT false,
    created_at    TIMESTAMPTZ NOT NULL DEFAULT now(),
    updated_at    TIMESTAMPTZ NOT NULL DEFAULT now()
);

CREATE INDEX IF NOT EXISTS dashboards_owner ON dashboards (owner_user_id);
