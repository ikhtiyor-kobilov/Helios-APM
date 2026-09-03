-- Phase 11: what the ingest path decided, so quick setup can say why nothing
-- has arrived instead of showing a spinner.
--
-- Counters, not one row per request: the ingest path is the hot path, and a
-- database write per span is exactly the failure this tool exists to detect in
-- other people's systems.
CREATE TABLE IF NOT EXISTS ingest_events (
    id           BIGSERIAL PRIMARY KEY,
    -- The public half of the key that was presented, or '' when none was.
    -- Never the key itself: this table is read by every screen that shows
    -- onboarding progress, and a credential in it would be a credential in all
    -- of them.
    key_prefix   TEXT        NOT NULL DEFAULT '',
    -- Empty until a payload decodes far enough to name a service, which is
    -- itself the signal that separates "rejected" from "arrived under a name
    -- you did not expect".
    service_name TEXT        NOT NULL DEFAULT '',
    outcome      TEXT        NOT NULL
                 CHECK (outcome IN ('accepted', 'auth_rejected', 'payload_rejected')),
    events       BIGINT      NOT NULL DEFAULT 0,
    -- The last reason, kept for the one case where the outcome is not enough:
    -- "payload_rejected" is a category, "unsupported content type" is an
    -- answer.
    detail       TEXT        NOT NULL DEFAULT '',
    first_at     TIMESTAMPTZ NOT NULL DEFAULT now(),
    last_at      TIMESTAMPTZ NOT NULL DEFAULT now(),
    UNIQUE (key_prefix, service_name, outcome)
);

-- The wizard's query is "anything in the last few minutes for this key", and
-- the sweeper's is "anything older than a fortnight".
CREATE INDEX IF NOT EXISTS idx_ingest_events_last ON ingest_events (last_at DESC);

-- Quick setup mints a key per service it walks somebody through, and those
-- keys need to be findable again — otherwise the second visit issues a second
-- key for the same service and nobody knows which one is live.
ALTER TABLE api_keys ADD COLUMN IF NOT EXISTS service_name TEXT NOT NULL DEFAULT '';
CREATE INDEX IF NOT EXISTS idx_api_keys_service ON api_keys (service_name)
    WHERE service_name <> '';
