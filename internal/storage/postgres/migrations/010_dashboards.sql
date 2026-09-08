-- Phase 17: several questions on one screen, sharing one window.
--
-- Saved views (migration 008) stopped the retyping of a filter set but not the
-- tab-switching: a view is still one page. A dashboard is an ordered list of
-- panels plus a window, and nothing else — no query language, no external data
-- source, no per-panel alerting. Each of those is a product with decisions
-- behind it that have not been made.
CREATE TABLE IF NOT EXISTS dashboards (
    id          BIGSERIAL   PRIMARY KEY,
    -- The owner, and the only account that may write. Taken from the session
    -- and never from a request body, exactly as a saved view's is.
    user_id     BIGINT      NOT NULL REFERENCES users (id) ON DELETE CASCADE,
    -- Optional. Set, the dashboard is readable by that team's members; writes
    -- stay with the owner. It is the smallest thing that answers "the team's
    -- dashboard" without inventing a per-object ACL beside roles, teams and
    -- API-key scopes. ON DELETE SET NULL: deleting a team must not delete the
    -- work somebody did inside it.
    team_id     BIGINT      REFERENCES teams (id) ON DELETE SET NULL,
    name        TEXT        NOT NULL CHECK (length(trim(name)) > 0),
    description TEXT        NOT NULL DEFAULT '',
    -- The default relative window, e.g. '15m' or '24h'. Stored so that opening
    -- a dashboard asks the same question it asked yesterday; the console's
    -- picker still overrides it for the current visit.
    time_window TEXT        NOT NULL DEFAULT '1h',
    created_at  TIMESTAMPTZ NOT NULL DEFAULT now(),
    updated_at  TIMESTAMPTZ NOT NULL DEFAULT now(),

    -- One name per owner. Two identically named dashboards are
    -- indistinguishable in the list, which is the same reason saved views are
    -- unique per person and route.
    UNIQUE (user_id, name)
);

CREATE INDEX IF NOT EXISTS dashboards_by_user ON dashboards (user_id, lower(name));
-- The list query asks "mine, plus my teams'", and the second half of that is
-- this index.
CREATE INDEX IF NOT EXISTS dashboards_by_team ON dashboards (team_id) WHERE team_id IS NOT NULL;

-- A panel is a query kind, its parameters and a chart type.
--
-- Panels are replaced wholesale when a dashboard is saved: it is edited as a
-- document — add one, move two, save — and a per-panel PATCH protocol would be
-- three more endpoints and a merge conflict for no gain at this size.
CREATE TABLE IF NOT EXISTS dashboard_panels (
    id           BIGSERIAL PRIMARY KEY,
    dashboard_id BIGINT    NOT NULL REFERENCES dashboards (id) ON DELETE CASCADE,
    -- Ordering hint, normalised to 0..n-1 on write. Deliberately not UNIQUE
    -- with dashboard_id: a reorder would trip the constraint mid-statement.
    position     INTEGER   NOT NULL DEFAULT 0,
    title        TEXT      NOT NULL DEFAULT '',
    -- One of the queries the API already answers. The set is closed and
    -- validated in Go rather than by a CHECK here, so adding a source is a
    -- code change with a test rather than a migration on a live table.
    kind         TEXT      NOT NULL CHECK (length(kind) > 0),
    -- The kind's parameters. JSON rather than columns for the reason a saved
    -- view stores a query string: they differ per kind, and named columns
    -- would mean a migration every time a source grew a control. Unlike a
    -- view's opaque string these are validated per kind before they are
    -- stored, so a stored panel cannot make a request the console would not.
    params       JSONB     NOT NULL DEFAULT '{}'::jsonb,
    chart        TEXT      NOT NULL DEFAULT 'line',
    -- Columns out of twelve. A pixel grid does not survive a narrow screen,
    -- and the layouts people ask for are "wide chart, then two half-width".
    span         INTEGER   NOT NULL DEFAULT 12 CHECK (span BETWEEN 1 AND 12)
);

CREATE INDEX IF NOT EXISTS dashboard_panels_by_dashboard
    ON dashboard_panels (dashboard_id, position);
