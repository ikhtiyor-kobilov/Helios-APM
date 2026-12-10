-- Remote configuration for agents under an OpAMP supervisor.
--
-- agent_remote_configs is what HELIOS asks an agent to run on top of its own
-- files: the settings someone chose in the console, the YAML they became and
-- its hash. The API writes it; the collector reads it on every report and
-- sends it until the agent says it worked on that hash. A table of its own,
-- not columns on agents: the collector rewrites an agent's row on every
-- report, and would put back an old configuration set in between.
--
-- The agents columns are the agent's own word on it: the hash it works on,
-- applying/applied/failed, and the last hash it failed to apply with its error
-- text. The failed hash is apart because a supervisor that rolls back reports
-- the configuration it went back to as applied.

CREATE TABLE IF NOT EXISTS agent_remote_configs (
    instance_uid TEXT        PRIMARY KEY REFERENCES agents (instance_uid) ON DELETE CASCADE,
    settings     JSONB       NOT NULL DEFAULT '{}'::jsonb,
    body         TEXT        NOT NULL,
    hash         TEXT        NOT NULL,
    updated_by   TEXT        NOT NULL DEFAULT '',
    updated_at   TIMESTAMPTZ NOT NULL DEFAULT now()
);

ALTER TABLE agents
    ADD COLUMN IF NOT EXISTS remote_config_hash   TEXT NOT NULL DEFAULT '',
    ADD COLUMN IF NOT EXISTS remote_config_status TEXT NOT NULL DEFAULT '',
    ADD COLUMN IF NOT EXISTS remote_config_failed_hash TEXT NOT NULL DEFAULT '',
    ADD COLUMN IF NOT EXISTS remote_config_error  TEXT NOT NULL DEFAULT '';
