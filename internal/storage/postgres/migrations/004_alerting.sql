-- Phase 12: alerting state, silences, delivery and the on-call rota.
--
-- Phase 0 declared alert_rules, notification_channels and incidents and left
-- them empty. This migration widens the two CHECK constraints that were written
-- before the rule kinds and channels were decided, adds the columns a rule
-- needs to be evaluated, and creates the tables that make alerting survivable
-- rather than merely possible.

-- A heartbeat rule was not foreseen in phase 0, and a constraint that refuses a
-- kind the evaluator implements would be a rule nobody can save.
ALTER TABLE alert_rules DROP CONSTRAINT IF EXISTS alert_rules_kind_check;
ALTER TABLE alert_rules ADD CONSTRAINT alert_rules_kind_check
    CHECK (kind IN ('slo_burn', 'threshold', 'baseline_deviation', 'heartbeat'));

ALTER TABLE notification_channels DROP CONSTRAINT IF EXISTS notification_channels_kind_check;
ALTER TABLE notification_channels ADD CONSTRAINT notification_channels_kind_check
    CHECK (kind IN ('webhook', 'slack', 'email', 'telegram'));

-- How long the condition must hold before anybody is told. Zero fires on the
-- first evaluation, which is what a heartbeat wants: its patience is already in
-- its staleness window.
ALTER TABLE alert_rules ADD COLUMN IF NOT EXISTS for_seconds INTEGER NOT NULL DEFAULT 0;
ALTER TABLE alert_rules ADD COLUMN IF NOT EXISTS operation TEXT NOT NULL DEFAULT '';
ALTER TABLE alert_rules ADD COLUMN IF NOT EXISTS escalate_after_seconds INTEGER NOT NULL DEFAULT 0;

-- One row per fingerprint — rule, service, environment, operation — not one per
-- evaluation. This table is the deduplication: a condition true for an hour
-- updates one row a hundred and twenty times and produces one message.
CREATE TABLE IF NOT EXISTS alert_state (
    fingerprint      TEXT        PRIMARY KEY,
    alert_rule_id    BIGINT      NOT NULL REFERENCES alert_rules (id) ON DELETE CASCADE,
    service_name     TEXT        NOT NULL DEFAULT '',
    deployment_env   TEXT        NOT NULL DEFAULT '',
    operation        TEXT        NOT NULL DEFAULT '',
    phase            TEXT        NOT NULL DEFAULT 'ok'
                     CHECK (phase IN ('ok', 'pending', 'firing', 'resolved')),
    value            DOUBLE PRECISION NOT NULL DEFAULT 0,
    summary          TEXT        NOT NULL DEFAULT '',
    since            TIMESTAMPTZ NOT NULL DEFAULT now(),
    -- Kept across the transition into resolved, which `since` is not, so the
    -- recovery message can say how long the problem lasted.
    firing_since     TIMESTAMPTZ,
    last_evaluated_at TIMESTAMPTZ NOT NULL DEFAULT now(),
    last_notified_at TIMESTAMPTZ,
    acknowledged_at  TIMESTAMPTZ,
    acknowledged_by  TEXT        NOT NULL DEFAULT '',
    escalated_at     TIMESTAMPTZ,
    -- The RCA answer as it stood when the alert fired. Frozen, because the
    -- telemetry it was computed from ages out and a postmortem read next month
    -- still needs the evidence.
    rca_snapshot     JSONB       NOT NULL DEFAULT '{}'::jsonb
);
CREATE INDEX IF NOT EXISTS idx_alert_state_phase ON alert_state (phase, since DESC);
CREATE INDEX IF NOT EXISTS idx_alert_state_rule ON alert_state (alert_rule_id);

-- Silences and maintenance windows are one table because they are one idea:
-- do not tell anybody about this, for this reason, until this time.
CREATE TABLE IF NOT EXISTS silences (
    id             BIGSERIAL PRIMARY KEY,
    reason         TEXT        NOT NULL,
    -- Kept as text as well as a reference, so a departed colleague's silence
    -- still says who created it.
    author         TEXT        NOT NULL DEFAULT '',
    author_user_id BIGINT      REFERENCES users (id) ON DELETE SET NULL,
    service_name   TEXT        NOT NULL DEFAULT '',
    deployment_env TEXT        NOT NULL DEFAULT '',
    operation      TEXT        NOT NULL DEFAULT '',
    alert_rule_id  BIGINT      REFERENCES alert_rules (id) ON DELETE CASCADE,
    severity       TEXT        NOT NULL DEFAULT '',
    starts_at      TIMESTAMPTZ NOT NULL DEFAULT now(),
    ends_at        TIMESTAMPTZ NOT NULL,
    recurrence     TEXT        NOT NULL DEFAULT 'none'
                   CHECK (recurrence IN ('none', 'weekly')),
    -- 0 = Sunday, matching Go's time.Weekday. Empty means every day.
    weekdays       SMALLINT[]  NOT NULL DEFAULT '{}',
    daily_start    TEXT        NOT NULL DEFAULT '',
    daily_end      TEXT        NOT NULL DEFAULT '',
    created_at     TIMESTAMPTZ NOT NULL DEFAULT now()
);
CREATE INDEX IF NOT EXISTS idx_silences_window ON silences (ends_at DESC);

-- Which channels a rule delivers to. is_escalation separates the second
-- audience from the first: escalating to the same chat that already ignored the
-- alert is not escalation.
CREATE TABLE IF NOT EXISTS alert_rule_channels (
    alert_rule_id BIGINT  NOT NULL REFERENCES alert_rules (id) ON DELETE CASCADE,
    channel_id    BIGINT  NOT NULL REFERENCES notification_channels (id) ON DELETE CASCADE,
    is_escalation BOOLEAN NOT NULL DEFAULT FALSE,
    PRIMARY KEY (alert_rule_id, channel_id, is_escalation)
);

-- One row per delivery attempt. A notification that failed silently is
-- indistinguishable from one nobody read, so failures are stored with the error
-- the channel gave rather than only logged.
CREATE TABLE IF NOT EXISTS notification_deliveries (
    id           BIGSERIAL PRIMARY KEY,
    channel_id   BIGINT      REFERENCES notification_channels (id) ON DELETE SET NULL,
    fingerprint  TEXT        NOT NULL DEFAULT '',
    group_key    TEXT        NOT NULL DEFAULT '',
    notification TEXT        NOT NULL
                 CHECK (notification IN ('firing', 'resolved', 'escalation', 'test')),
    status       TEXT        NOT NULL DEFAULT 'pending'
                 CHECK (status IN ('pending', 'sent', 'failed')),
    attempts     INTEGER     NOT NULL DEFAULT 0,
    last_error   TEXT        NOT NULL DEFAULT '',
    -- What was actually sent, so "did they get the runbook link" has an answer.
    payload      TEXT        NOT NULL DEFAULT '',
    next_attempt_at TIMESTAMPTZ,
    created_at   TIMESTAMPTZ NOT NULL DEFAULT now(),
    delivered_at TIMESTAMPTZ
);
CREATE INDEX IF NOT EXISTS idx_deliveries_pending
    ON notification_deliveries (status, next_attempt_at)
    WHERE status = 'pending';
CREATE INDEX IF NOT EXISTS idx_deliveries_time ON notification_deliveries (created_at DESC);

-- The rota exists so a message can name somebody. An alert in a group chat with
-- no name on it is one everybody assumes somebody else is handling.
CREATE TABLE IF NOT EXISTS oncall_rotas (
    id         BIGSERIAL PRIMARY KEY,
    name       TEXT        NOT NULL UNIQUE,
    created_at TIMESTAMPTZ NOT NULL DEFAULT now()
);

CREATE TABLE IF NOT EXISTS oncall_shifts (
    id        BIGSERIAL PRIMARY KEY,
    rota_id   BIGINT      NOT NULL REFERENCES oncall_rotas (id) ON DELETE CASCADE,
    user_id   BIGINT      NOT NULL REFERENCES users (id) ON DELETE CASCADE,
    starts_at TIMESTAMPTZ NOT NULL,
    ends_at   TIMESTAMPTZ NOT NULL
);
CREATE INDEX IF NOT EXISTS idx_oncall_shifts_window ON oncall_shifts (rota_id, starts_at, ends_at);
