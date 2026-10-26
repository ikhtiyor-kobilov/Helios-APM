-- Alert policies: route alerts to channels by severity, service, environment
-- and rule kind, on top of each rule's own channels.
--
-- The filters are one JSONB document because they are read and written
-- whole, never queried field by field: the evaluator loads every enabled
-- policy once per delivery and matches in Go.
CREATE TABLE IF NOT EXISTS alert_policies (
    id          BIGSERIAL PRIMARY KEY,
    name        TEXT        NOT NULL UNIQUE,
    is_enabled  BOOLEAN     NOT NULL DEFAULT TRUE,
    definition  JSONB       NOT NULL DEFAULT '{}'::jsonb,
    created_at  TIMESTAMPTZ NOT NULL DEFAULT now()
);
