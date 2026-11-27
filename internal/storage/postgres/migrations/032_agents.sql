-- The agents that report to HELIOS over OpAMP: what each says it is, how it
-- says it is doing, and the configuration it says it runs.
--
-- Everything here is the agent's own report. Nothing is inferred: a column the
-- agent never sent stays empty, and the console says so rather than guessing.
--
-- instance_uid is the agent's own id (16 bytes, sent as such), kept as hex.
-- The description is two attribute maps, as OpAMP sends them: identifying
-- (service.name, service.version, service.instance.id) and non-identifying
-- (host.name, os.type, host.arch). effective_config is the agent's running
-- configuration as text, with secret values replaced before it is stored.

CREATE TABLE IF NOT EXISTS agents (
    instance_uid      TEXT        PRIMARY KEY,
    key_prefix        TEXT        NOT NULL DEFAULT '',
    identifying       JSONB       NOT NULL DEFAULT '{}'::jsonb,
    non_identifying   JSONB       NOT NULL DEFAULT '{}'::jsonb,
    capabilities      BIGINT      NOT NULL DEFAULT 0,
    -- NULL until the agent reports its health: unknown is not healthy.
    healthy           BOOLEAN,
    health_status     TEXT        NOT NULL DEFAULT '',
    last_error        TEXT        NOT NULL DEFAULT '',
    started_at        TIMESTAMPTZ,
    -- Per component (pipelines, receivers, exporters), as the agent reports it.
    components        JSONB       NOT NULL DEFAULT '{}'::jsonb,
    effective_config  TEXT        NOT NULL DEFAULT '',
    config_reported_at TIMESTAMPTZ,
    sequence_num      BIGINT      NOT NULL DEFAULT 0,
    first_seen_at     TIMESTAMPTZ NOT NULL DEFAULT now(),
    last_seen_at      TIMESTAMPTZ NOT NULL DEFAULT now(),
    -- Set when the agent said goodbye; cleared when it reports again.
    disconnected_at   TIMESTAMPTZ
);

CREATE INDEX IF NOT EXISTS agents_last_seen_idx ON agents (last_seen_at DESC);
