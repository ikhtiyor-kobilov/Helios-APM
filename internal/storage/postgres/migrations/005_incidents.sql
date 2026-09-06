-- Phase 15: the incident lifecycle, its timeline, and annotations.
--
-- The incidents and annotations tables were declared in phase 0 and written to
-- by nothing. This migration adds the columns a lifecycle needs, the index that
-- makes deduplication an invariant rather than a convention, and the one table
-- a postmortem reads.

-- The columns phase 0 could not have known about, because the alerting side
-- that fills them did not exist until phase 12.
--
-- fingerprint is the alert's identity — rule, service, environment, operation.
-- It is what joins a re-firing alert to the incident already open for it.
ALTER TABLE incidents ADD COLUMN IF NOT EXISTS fingerprint TEXT NOT NULL DEFAULT '';
ALTER TABLE incidents ADD COLUMN IF NOT EXISTS summary TEXT NOT NULL DEFAULT '';
ALTER TABLE incidents ADD COLUMN IF NOT EXISTS assignee_id BIGINT REFERENCES users (id) ON DELETE SET NULL;
-- The display name beside the reference: a postmortem read next year must still
-- say who owned it, and the user row may be gone by then.
ALTER TABLE incidents ADD COLUMN IF NOT EXISTS assignee_name TEXT NOT NULL DEFAULT '';
ALTER TABLE incidents ADD COLUMN IF NOT EXISTS mitigated_at TIMESTAMPTZ;
ALTER TABLE incidents ADD COLUMN IF NOT EXISTS updated_at TIMESTAMPTZ NOT NULL DEFAULT now();

-- The three things only a human knows. Separate columns rather than one blob,
-- because the export gives each its own heading and because "which incidents
-- still have no root cause written" is a question worth being able to ask.
ALTER TABLE incidents ADD COLUMN IF NOT EXISTS impact TEXT NOT NULL DEFAULT '';
ALTER TABLE incidents ADD COLUMN IF NOT EXISTS root_cause TEXT NOT NULL DEFAULT '';
ALTER TABLE incidents ADD COLUMN IF NOT EXISTS lessons TEXT NOT NULL DEFAULT '';

-- One open incident per alert fingerprint, enforced by the database rather than
-- by a check in the evaluator. Two collectors racing for the same tick should
-- both be holding the advisory lock and neither should win twice, but an
-- invariant the schema cannot express is one that eventually breaks — and two
-- open incidents for one problem split its evidence in half.
--
-- Partial, so declared-by-hand incidents (fingerprint '') never collide, and so
-- a resolved incident does not block the same alert firing again next week.
CREATE UNIQUE INDEX IF NOT EXISTS idx_incidents_open_fingerprint
    ON incidents (fingerprint)
    WHERE fingerprint <> '' AND status <> 'resolved';

CREATE INDEX IF NOT EXISTS idx_incidents_service_time
    ON incidents (service_name, started_at DESC);

-- The timeline. Comments, status changes and assignments are rows here, not
-- three tables: a postmortem reads one chronology, and three tables joined on a
-- timestamp is that chronology rebuilt on every read.
CREATE TABLE IF NOT EXISTS incident_events (
    id          BIGSERIAL   PRIMARY KEY,
    incident_id BIGINT      NOT NULL REFERENCES incidents (id) ON DELETE CASCADE,
    kind        TEXT        NOT NULL
                CHECK (kind IN ('detected', 'status', 'assigned', 'comment', 'alert', 'note')),
    -- A display name copied at write time, not a reference to users. The
    -- timeline must still read correctly after somebody leaves.
    actor       TEXT        NOT NULL DEFAULT 'helios',
    text        TEXT        NOT NULL DEFAULT '',
    metadata    JSONB       NOT NULL DEFAULT '{}'::jsonb,
    occurred_at TIMESTAMPTZ NOT NULL DEFAULT now()
);
CREATE INDEX IF NOT EXISTS idx_incident_events_incident
    ON incident_events (incident_id, occurred_at);

-- Annotations become windows, not only moments: a maintenance and a load test
-- both have an end, and a chart that draws them as instants hides how long they
-- covered.
ALTER TABLE annotations ADD COLUMN IF NOT EXISTS ends_at TIMESTAMPTZ;
ALTER TABLE annotations ADD COLUMN IF NOT EXISTS deployment_env TEXT NOT NULL DEFAULT '';
ALTER TABLE annotations ADD COLUMN IF NOT EXISTS kind TEXT NOT NULL DEFAULT '';
ALTER TABLE annotations ADD COLUMN IF NOT EXISTS author_name TEXT NOT NULL DEFAULT '';
ALTER TABLE annotations ADD COLUMN IF NOT EXISTS incident_id BIGINT REFERENCES incidents (id) ON DELETE SET NULL;
CREATE INDEX IF NOT EXISTS idx_annotations_time ON annotations (occurred_at DESC);
CREATE INDEX IF NOT EXISTS idx_annotations_service_time ON annotations (service_name, occurred_at DESC);
