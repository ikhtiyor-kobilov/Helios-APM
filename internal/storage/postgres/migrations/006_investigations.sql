-- Phase 19: the computed investigation behind an incident.
--
-- An investigation is expensive to compute and cheap to store: it reads a
-- window of spans, logs and metrics, runs six detectors over each series and
-- builds a graph. Recomputing it on every page load would put that on a
-- request thread, which is the one thing the phase is not allowed to do.
--
-- The result is one JSONB document per incident rather than a table per
-- concept. Three reasons, in order of how much they matter:
--
--  1. It is read whole. The incident page asks for the root cause, the
--     evidence, the chain, the blast radius and the playbook together, and a
--     document is one row instead of six joins.
--  2. It is a snapshot of an argument, not live data. The spans it was
--     computed from age out in days and a postmortem is read for years, so
--     what has to survive is the reasoning exactly as it stood, including the
--     weights that produced the score. Normalising it would mean a future
--     weight change silently rewriting last quarter's conclusions.
--  3. Nothing queries inside it. Every question anybody asks across
--     investigations — which deployment, which fingerprint, which service —
--     is answered by investigation_links below, which is a real table with
--     real indexes.

CREATE TABLE IF NOT EXISTS investigations (
    id           BIGSERIAL   PRIMARY KEY,
    incident_id  BIGINT      NOT NULL REFERENCES incidents (id) ON DELETE CASCADE,
    -- The window the analysis covered. Stored because "why does this say the
    -- database was fine" is usually answered by "it looked at the wrong ten
    -- minutes".
    range_from   TIMESTAMPTZ NOT NULL,
    range_to     TIMESTAMPTZ NOT NULL,

    -- The headline, denormalised out of the document so a list of incidents
    -- can show its root cause without parsing every investigation.
    root_component TEXT      NOT NULL DEFAULT '',
    root_score     REAL      NOT NULL DEFAULT 0,
    severity       TEXT      NOT NULL DEFAULT 'low'
                   CHECK (severity IN ('none', 'low', 'medium', 'high', 'critical')),
    -- The first bad event's own moment, for the same reason.
    first_bad_at   TIMESTAMPTZ,
    playbook_id    TEXT      NOT NULL DEFAULT '',

    document     JSONB       NOT NULL,
    -- The engine version that produced it. A conclusion computed by different
    -- arithmetic is a different conclusion, and one that cannot say which
    -- arithmetic it used is not auditable.
    engine       TEXT        NOT NULL DEFAULT '',
    -- What produced it: the worker's tick, or somebody pressing Investigate.
    source       TEXT        NOT NULL DEFAULT 'worker'
                 CHECK (source IN ('worker', 'manual', 'detection')),
    computed_at  TIMESTAMPTZ NOT NULL DEFAULT now()
);

-- Superseded rather than updated: an investigation is evidence, and an
-- operator who read one at 03:10 must be able to find what they read. The
-- index makes "the current one" a single-row lookup anyway.
CREATE INDEX IF NOT EXISTS idx_investigations_incident
    ON investigations (incident_id, computed_at DESC);

-- The cross-investigation index. Everything anybody asks *across* incidents is
-- a lookup here rather than a scan through JSONB.
CREATE TABLE IF NOT EXISTS investigation_links (
    id              BIGSERIAL PRIMARY KEY,
    investigation_id BIGINT   NOT NULL REFERENCES investigations (id) ON DELETE CASCADE,
    incident_id     BIGINT    NOT NULL REFERENCES incidents (id) ON DELETE CASCADE,
    -- kind says what the reference is, so one table answers "which incidents
    -- did this deploy cause", "where else has this fingerprint appeared" and
    -- "what else has this dependency broken".
    kind            TEXT      NOT NULL
                    CHECK (kind IN ('fingerprint', 'deployment', 'service', 'dependency', 'playbook')),
    reference       TEXT      NOT NULL,
    -- weight is how central the reference was: the root component's service
    -- link is worth more than a service that appeared once in the blast
    -- radius, and similarity ranking reads it.
    weight          REAL      NOT NULL DEFAULT 1,
    created_at      TIMESTAMPTZ NOT NULL DEFAULT now(),
    UNIQUE (investigation_id, kind, reference)
);

CREATE INDEX IF NOT EXISTS idx_investigation_links_reference
    ON investigation_links (kind, reference, created_at DESC);
CREATE INDEX IF NOT EXISTS idx_investigation_links_incident
    ON investigation_links (incident_id);
