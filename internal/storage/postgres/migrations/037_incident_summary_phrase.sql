-- An incident's summary in catalogue form.
--
-- The summary an alert opens an incident with is an English sentence ("no
-- telemetry for 10m30s"). Its timeline row has carried the same sentence as a
-- phrase since the console learned to speak the reader's language, but the
-- incident list, the overview and the event stream read the incident row, and
-- that row had only the English. NULL for an incident a person declared: what
-- they wrote is shown as written.
ALTER TABLE incidents ADD COLUMN IF NOT EXISTS summary_phrase JSONB;

-- Incidents opened before this column existed get the phrase their own
-- "detected" row already holds. Only where that row says the same sentence as
-- the summary, so a phrase never stands in for text it does not say.
UPDATE incidents i
SET summary_phrase = (e.metadata ->> 'phrase')::jsonb
FROM incident_events e
WHERE e.incident_id = i.id
  AND e.kind = 'detected'
  AND i.summary_phrase IS NULL
  AND i.summary <> ''
  AND e.text = i.summary
  AND coalesce(e.metadata ->> 'phrase', '') <> '';
