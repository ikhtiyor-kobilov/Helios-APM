-- Real user monitoring: the applications whose users are measured in their
-- browser or on their phone.
--
-- name becomes the service.name of everything the app sends, so it is unique
-- across apps. public_key is printed in the app's pages: it is an identifier,
-- not a secret, and the collector lets it write only this app's RUM data, from
-- allowed_origins (empty: any), at a bounded rate. console marks the one web
-- app the HELIOS console reports its own use to.
CREATE TABLE IF NOT EXISTS rum_apps (
    id              BIGSERIAL   PRIMARY KEY,
    name            TEXT        NOT NULL UNIQUE CHECK (length(name) BETWEEN 1 AND 64),
    platform        TEXT        NOT NULL CHECK (platform IN ('web', 'android', 'ios')),
    public_key      TEXT        NOT NULL UNIQUE,
    allowed_origins TEXT[]      NOT NULL DEFAULT '{}',
    sample_rate     REAL        NOT NULL DEFAULT 1 CHECK (sample_rate > 0 AND sample_rate <= 1),
    enabled         BOOLEAN     NOT NULL DEFAULT true,
    console         BOOLEAN     NOT NULL DEFAULT false,
    created_at      TIMESTAMPTZ NOT NULL DEFAULT now(),
    created_by      TEXT        NOT NULL DEFAULT ''
);

-- At most one app watches the console.
CREATE UNIQUE INDEX IF NOT EXISTS rum_apps_one_console ON rum_apps (console) WHERE console;
