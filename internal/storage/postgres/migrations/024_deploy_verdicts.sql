-- Deploy verdicts: each deploy's release comparison, taken a fixed time after
-- it by the deploy watcher (internal/deploywatch) and kept beside the change.
--
-- One row per change, written once: a verdict is what the minutes after the
-- deploy said, and re-judging it a day later would compare different traffic.
-- The comparison is JSONB because it is read and written whole; `verdict` is
-- its own column so the timeline can filter on it without opening the body.
CREATE TABLE IF NOT EXISTS deploy_verdicts (
    change_id  BIGINT      PRIMARY KEY REFERENCES change_events (id) ON DELETE CASCADE,
    verdict    TEXT        NOT NULL CHECK (verdict IN ('regressed', 'improved', 'unchanged', 'insufficient')),
    body       JSONB       NOT NULL,
    judged_at  TIMESTAMPTZ NOT NULL DEFAULT now()
);
