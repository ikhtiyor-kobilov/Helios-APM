-- Phase 18: a limit per ingest key, and a name for the outcome when it is hit.
--
-- The guard already refuses a bad key and counts every outcome, but a valid key
-- may send anything. One misconfigured exporter in a debug loop fills the ring
-- buffer, spills to the WAL and pushes every other service's spans out — and
-- until now the console showed nothing that said which key did it.
--
-- Both limits default to 0, which means unlimited. That is deliberate: an
-- upgrade must not start refusing traffic that was flowing yesterday, and a
-- quota nobody chose is a quota nobody can explain at three in the morning.
ALTER TABLE api_keys ADD COLUMN IF NOT EXISTS quota_rps INTEGER NOT NULL DEFAULT 0
    CHECK (quota_rps >= 0);
ALTER TABLE api_keys ADD COLUMN IF NOT EXISTS quota_bytes_per_minute BIGINT NOT NULL DEFAULT 0
    CHECK (quota_bytes_per_minute >= 0);

-- The fourth ingest outcome. Without it a throttled exporter is indistinguishable
-- from one that stopped sending, which is the failure this whole table exists to
-- remove.
--
-- The constraint is replaced rather than added to: PostgreSQL has no "extend a
-- CHECK", and the name is the one migration 003 left to the server, so it is
-- looked up rather than guessed.
DO $$
DECLARE
    constraint_name text;
BEGIN
    SELECT con.conname INTO constraint_name
    FROM pg_constraint con
    JOIN pg_class rel ON rel.oid = con.conrelid
    WHERE rel.relname = 'ingest_events'
      AND con.contype = 'c'
      AND pg_get_constraintdef(con.oid) LIKE '%payload_rejected%';

    IF constraint_name IS NOT NULL THEN
        EXECUTE format('ALTER TABLE ingest_events DROP CONSTRAINT %I', constraint_name);
    END IF;
END
$$;

ALTER TABLE ingest_events ADD CONSTRAINT ingest_events_outcome_check
    CHECK (outcome IN ('accepted', 'auth_rejected', 'payload_rejected', 'quota_rejected'));
