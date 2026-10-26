-- Synthetic checks: URLs HELIOS asks on a schedule, and what they answered.
--
-- Results live here rather than in ClickHouse because there are few of them —
-- one row per check per interval, trimmed after a week — and they are read
-- next to the check they belong to.
CREATE TABLE IF NOT EXISTS synthetic_checks (
    id               BIGSERIAL PRIMARY KEY,
    name             TEXT        NOT NULL UNIQUE,
    url              TEXT        NOT NULL,
    method           TEXT        NOT NULL DEFAULT 'GET',
    expect_status    INTEGER     NOT NULL DEFAULT 0,
    contains         TEXT        NOT NULL DEFAULT '',
    interval_seconds INTEGER     NOT NULL DEFAULT 60,
    timeout_ms       INTEGER     NOT NULL DEFAULT 5000,
    is_enabled       BOOLEAN     NOT NULL DEFAULT TRUE,
    service_name     TEXT        NOT NULL DEFAULT '',
    deployment_env   TEXT        NOT NULL DEFAULT '',
    created_at       TIMESTAMPTZ NOT NULL DEFAULT now()
);

CREATE TABLE IF NOT EXISTS synthetic_results (
    check_id    BIGINT           NOT NULL REFERENCES synthetic_checks(id) ON DELETE CASCADE,
    at          TIMESTAMPTZ      NOT NULL,
    ok          BOOLEAN          NOT NULL,
    status      INTEGER          NOT NULL DEFAULT 0,
    duration_ms DOUBLE PRECISION NOT NULL DEFAULT 0,
    error       TEXT             NOT NULL DEFAULT ''
);

CREATE INDEX IF NOT EXISTS synthetic_results_check_at ON synthetic_results (check_id, at DESC);
CREATE INDEX IF NOT EXISTS synthetic_results_at ON synthetic_results (at);

-- A synthetic rule watches one check's availability.
ALTER TABLE alert_rules DROP CONSTRAINT IF EXISTS alert_rules_kind_check;
ALTER TABLE alert_rules ADD CONSTRAINT alert_rules_kind_check
    CHECK (kind IN ('slo_burn', 'threshold', 'baseline_deviation', 'heartbeat', 'health', 'log_match', 'synthetic'));
