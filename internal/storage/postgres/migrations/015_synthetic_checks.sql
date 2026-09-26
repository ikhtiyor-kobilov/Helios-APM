-- Synthetic checks: a question asked of a URL on a timer.
--
-- The runs themselves are spans in ClickHouse, where every chart, objective
-- and rule already reads from. What lives here is the definition, and the last
-- run beside it so the list screen can say "up, 84ms, twelve seconds ago"
-- without a query into a month of spans.
CREATE TABLE IF NOT EXISTS synthetic_checks (
    id               BIGSERIAL PRIMARY KEY,
    name             TEXT        NOT NULL,
    url              TEXT        NOT NULL,
    method           TEXT        NOT NULL DEFAULT 'GET' CHECK (method IN ('GET', 'HEAD')),
    expect_status    INTEGER     NOT NULL DEFAULT 0,
    expect_body      TEXT        NOT NULL DEFAULT '',
    interval_seconds INTEGER     NOT NULL CHECK (interval_seconds BETWEEN 30 AND 3600),
    timeout_ms       INTEGER     NOT NULL CHECK (timeout_ms BETWEEN 100 AND 30000),
    service          TEXT        NOT NULL,
    environment      TEXT        NOT NULL DEFAULT '',
    enabled          BOOLEAN     NOT NULL DEFAULT TRUE,

    last_run_at      TIMESTAMPTZ,
    last_duration_ms BIGINT,
    last_status      INTEGER,
    last_ok          BOOLEAN,
    last_error       TEXT,

    created_at       TIMESTAMPTZ NOT NULL DEFAULT now(),
    updated_at       TIMESTAMPTZ NOT NULL DEFAULT now()
);

CREATE UNIQUE INDEX IF NOT EXISTS synthetic_checks_name ON synthetic_checks (lower(name));
