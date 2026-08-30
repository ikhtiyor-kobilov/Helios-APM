-- HELIOS control plane. Low-volume, strongly-relational state that does not
-- belong in ClickHouse: identity, configuration, and the change log that
-- Change Intelligence joins against.

CREATE TABLE IF NOT EXISTS users (
    id            BIGSERIAL PRIMARY KEY,
    email         TEXT        NOT NULL UNIQUE,
    display_name  TEXT        NOT NULL DEFAULT '',
    role          TEXT        NOT NULL DEFAULT 'viewer'
                  CHECK (role IN ('owner', 'admin', 'editor', 'viewer')),
    password_hash TEXT        NOT NULL DEFAULT '',
    is_active     BOOLEAN     NOT NULL DEFAULT TRUE,
    created_at    TIMESTAMPTZ NOT NULL DEFAULT now(),
    updated_at    TIMESTAMPTZ NOT NULL DEFAULT now()
);

CREATE TABLE IF NOT EXISTS api_keys (
    id          BIGSERIAL PRIMARY KEY,
    name        TEXT        NOT NULL,
    -- Only the hash is stored; the plaintext key is shown once at creation.
    key_hash    TEXT        NOT NULL UNIQUE,
    key_prefix  TEXT        NOT NULL,
    scopes      TEXT[]      NOT NULL DEFAULT '{ingest}',
    created_by  BIGINT      REFERENCES users (id) ON DELETE SET NULL,
    last_used_at TIMESTAMPTZ,
    expires_at  TIMESTAMPTZ,
    revoked_at  TIMESTAMPTZ,
    created_at  TIMESTAMPTZ NOT NULL DEFAULT now()
);

-- Discovered from telemetry, then enriched by humans (owner, tier, repo).
CREATE TABLE IF NOT EXISTS service_registry (
    id              BIGSERIAL PRIMARY KEY,
    service_name    TEXT        NOT NULL,
    deployment_env  TEXT        NOT NULL DEFAULT 'production',
    display_name    TEXT        NOT NULL DEFAULT '',
    team            TEXT        NOT NULL DEFAULT '',
    tier            SMALLINT    NOT NULL DEFAULT 3 CHECK (tier BETWEEN 0 AND 5),
    repository_url  TEXT        NOT NULL DEFAULT '',
    runbook_url     TEXT        NOT NULL DEFAULT '',
    first_seen_at   TIMESTAMPTZ NOT NULL DEFAULT now(),
    last_seen_at    TIMESTAMPTZ NOT NULL DEFAULT now(),
    UNIQUE (service_name, deployment_env)
);

-- The Change Intelligence log. Every regression is joined against this.
CREATE TABLE IF NOT EXISTS change_events (
    id             BIGSERIAL PRIMARY KEY,
    kind           TEXT        NOT NULL
                   CHECK (kind IN ('deploy', 'rollback', 'config', 'feature_flag',
                                   'scale', 'infrastructure', 'manual')),
    service_name   TEXT        NOT NULL,
    deployment_env TEXT        NOT NULL DEFAULT 'production',
    version        TEXT        NOT NULL DEFAULT '',
    previous_version TEXT      NOT NULL DEFAULT '',
    title          TEXT        NOT NULL DEFAULT '',
    description    TEXT        NOT NULL DEFAULT '',
    author         TEXT        NOT NULL DEFAULT '',
    source         TEXT        NOT NULL DEFAULT 'api',
    commit_sha     TEXT        NOT NULL DEFAULT '',
    links          JSONB       NOT NULL DEFAULT '{}'::jsonb,
    metadata       JSONB       NOT NULL DEFAULT '{}'::jsonb,
    occurred_at    TIMESTAMPTZ NOT NULL,
    created_at     TIMESTAMPTZ NOT NULL DEFAULT now()
);
-- RCA scans "changes on service S within W +/- 30m", so this is the hot index.
CREATE INDEX IF NOT EXISTS idx_change_events_service_time
    ON change_events (service_name, occurred_at DESC);
CREATE INDEX IF NOT EXISTS idx_change_events_time
    ON change_events (occurred_at DESC);

CREATE TABLE IF NOT EXISTS slo_definitions (
    id               BIGSERIAL PRIMARY KEY,
    name             TEXT        NOT NULL,
    service_name     TEXT        NOT NULL,
    deployment_env   TEXT        NOT NULL DEFAULT 'production',
    operation        TEXT        NOT NULL DEFAULT '',
    sli_kind         TEXT        NOT NULL
                     CHECK (sli_kind IN ('availability', 'latency')),
    -- For latency SLOs: the threshold a request must beat to count as good.
    latency_threshold_ms INTEGER NOT NULL DEFAULT 0,
    objective        DOUBLE PRECISION NOT NULL
                     CHECK (objective > 0 AND objective < 1),
    window_days      INTEGER     NOT NULL DEFAULT 30 CHECK (window_days > 0),
    is_enabled       BOOLEAN     NOT NULL DEFAULT TRUE,
    created_at       TIMESTAMPTZ NOT NULL DEFAULT now(),
    updated_at       TIMESTAMPTZ NOT NULL DEFAULT now(),
    UNIQUE (service_name, deployment_env, name)
);

CREATE TABLE IF NOT EXISTS alert_rules (
    id             BIGSERIAL PRIMARY KEY,
    name           TEXT        NOT NULL,
    kind           TEXT        NOT NULL
                   CHECK (kind IN ('slo_burn', 'threshold', 'baseline_deviation')),
    service_name   TEXT        NOT NULL DEFAULT '',
    deployment_env TEXT        NOT NULL DEFAULT 'production',
    slo_id         BIGINT      REFERENCES slo_definitions (id) ON DELETE CASCADE,
    definition     JSONB       NOT NULL DEFAULT '{}'::jsonb,
    severity       TEXT        NOT NULL DEFAULT 'warning'
                   CHECK (severity IN ('info', 'warning', 'critical')),
    is_enabled     BOOLEAN     NOT NULL DEFAULT TRUE,
    created_at     TIMESTAMPTZ NOT NULL DEFAULT now(),
    updated_at     TIMESTAMPTZ NOT NULL DEFAULT now()
);

CREATE TABLE IF NOT EXISTS incidents (
    id             BIGSERIAL PRIMARY KEY,
    title          TEXT        NOT NULL,
    status         TEXT        NOT NULL DEFAULT 'open'
                   CHECK (status IN ('open', 'acknowledged', 'mitigated', 'resolved')),
    severity       TEXT        NOT NULL DEFAULT 'warning'
                   CHECK (severity IN ('info', 'warning', 'critical')),
    service_name   TEXT        NOT NULL DEFAULT '',
    deployment_env TEXT        NOT NULL DEFAULT 'production',
    alert_rule_id  BIGINT      REFERENCES alert_rules (id) ON DELETE SET NULL,
    -- Frozen RCA output at detection time, so the postmortem keeps the evidence
    -- even after the telemetry ages out.
    rca_snapshot   JSONB       NOT NULL DEFAULT '{}'::jsonb,
    started_at     TIMESTAMPTZ NOT NULL,
    acknowledged_at TIMESTAMPTZ,
    resolved_at    TIMESTAMPTZ,
    created_at     TIMESTAMPTZ NOT NULL DEFAULT now()
);
CREATE INDEX IF NOT EXISTS idx_incidents_status_time
    ON incidents (status, started_at DESC);

-- Holt-Winters state, refit hourly. Kept out of ClickHouse because it is
-- mutable per-series state, which MergeTree handles badly.
CREATE TABLE IF NOT EXISTS baseline_models (
    id             BIGSERIAL PRIMARY KEY,
    service_name   TEXT        NOT NULL,
    operation      TEXT        NOT NULL,
    deployment_env TEXT        NOT NULL DEFAULT 'production',
    metric         TEXT        NOT NULL
                   CHECK (metric IN ('latency_p99', 'latency_p50', 'error_rate', 'rate')),
    alpha          DOUBLE PRECISION NOT NULL,
    beta           DOUBLE PRECISION NOT NULL,
    gamma          DOUBLE PRECISION NOT NULL,
    season_length  INTEGER     NOT NULL,
    level          DOUBLE PRECISION NOT NULL,
    trend          DOUBLE PRECISION NOT NULL,
    seasonals      DOUBLE PRECISION[] NOT NULL DEFAULT '{}',
    residual_stddev DOUBLE PRECISION NOT NULL DEFAULT 0,
    sample_count   INTEGER     NOT NULL DEFAULT 0,
    fitted_at      TIMESTAMPTZ NOT NULL DEFAULT now(),
    UNIQUE (service_name, operation, deployment_env, metric)
);

CREATE TABLE IF NOT EXISTS annotations (
    id             BIGSERIAL PRIMARY KEY,
    service_name   TEXT        NOT NULL DEFAULT '',
    text           TEXT        NOT NULL,
    tags           TEXT[]      NOT NULL DEFAULT '{}',
    author_id      BIGINT      REFERENCES users (id) ON DELETE SET NULL,
    occurred_at    TIMESTAMPTZ NOT NULL,
    created_at     TIMESTAMPTZ NOT NULL DEFAULT now()
);

CREATE TABLE IF NOT EXISTS notification_channels (
    id         BIGSERIAL PRIMARY KEY,
    name       TEXT        NOT NULL UNIQUE,
    kind       TEXT        NOT NULL CHECK (kind IN ('webhook', 'slack', 'email')),
    config     JSONB       NOT NULL DEFAULT '{}'::jsonb,
    is_enabled BOOLEAN     NOT NULL DEFAULT TRUE,
    created_at TIMESTAMPTZ NOT NULL DEFAULT now()
);
