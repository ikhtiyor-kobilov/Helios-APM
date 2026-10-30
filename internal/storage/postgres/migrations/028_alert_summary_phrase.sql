-- An alert's summary in catalogue form: the key and values the console says
-- in the reader's language. The English sentence stays in `summary` — the
-- messages a channel sends, and an older console, read that one.
--
-- Nullable and without a default: a row written before this, or by a rule
-- whose sentence has no catalogue form (an objective's burn), has none, and
-- the console falls back to `summary`.

ALTER TABLE alert_state ADD COLUMN IF NOT EXISTS summary_phrase JSONB;
