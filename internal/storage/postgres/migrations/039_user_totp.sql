-- Two-step sign-in: one row per account that has started or finished setting
-- up an authenticator app.
--
-- enabled_at is NULL while the secret waits for its first code, so a setup
-- abandoned halfway never makes the account ask for one. recovery_hashes are
-- SHA-256 of the one-time recovery codes, removed as they are spent.
-- last_step is the newest thirty-second step a code was accepted from, which
-- is what makes a code good for one sign-in only.
--
-- shortcut: the secret is stored as the app needs it, like channel tokens;
-- encrypt it at rest once HELIOS has a key-management story.

CREATE TABLE IF NOT EXISTS user_totp (
    user_id         BIGINT      PRIMARY KEY REFERENCES users (id) ON DELETE CASCADE,
    secret          TEXT        NOT NULL,
    enabled_at      TIMESTAMPTZ,
    recovery_hashes TEXT[]      NOT NULL DEFAULT '{}',
    last_step       BIGINT      NOT NULL DEFAULT 0,
    updated_at      TIMESTAMPTZ NOT NULL DEFAULT now()
);
