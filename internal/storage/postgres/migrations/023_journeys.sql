-- Business journeys: transactions a customer goes through in order, read as a
-- funnel (clickhouse.JourneyFunnel).
--
-- The steps are a JSON array of {service, transaction} because they are read
-- and written whole — a journey is edited as one list, never step by step —
-- and their order is the journey. The name is unique so the list a person
-- picks from never shows two "Checkout"s.
CREATE TABLE IF NOT EXISTS journeys (
    id             BIGSERIAL   PRIMARY KEY,
    name           TEXT        NOT NULL UNIQUE CHECK (length(name) BETWEEN 1 AND 200),
    steps          JSONB       NOT NULL,
    window_minutes INTEGER     NOT NULL CHECK (window_minutes BETWEEN 1 AND 1440),
    note           TEXT        NOT NULL DEFAULT '',
    created_by     BIGINT      REFERENCES users (id) ON DELETE SET NULL,
    created_at     TIMESTAMPTZ NOT NULL DEFAULT now()
);
