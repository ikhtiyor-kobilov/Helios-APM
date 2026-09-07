-- Phase 17: a filter set somebody keeps retyping, given a name.
--
-- A saved view is one row per person per name. It stores the *query string*
-- rather than a parsed set of filters, for the same reason the console keeps
-- the query string when it navigates: the filters differ per page — a log
-- level here, a service and a status class there — and a schema that named
-- them would need a migration every time a page grew a control.
--
-- Views are private to the person who saved them. Sharing one is a different
-- feature with a different question behind it ("who may see this service"),
-- and a shared view that silently leaked a service filter across a team scope
-- would be the wrong kind of surprise.
CREATE TABLE IF NOT EXISTS saved_views (
    id         BIGSERIAL   PRIMARY KEY,
    user_id    BIGINT      NOT NULL REFERENCES users (id) ON DELETE CASCADE,
    name       TEXT        NOT NULL CHECK (length(trim(name)) > 0),
    -- The route the view belongs to, e.g. `/logs`. A view is offered on the
    -- page it was saved from: a log filter on the trace page is noise.
    route      TEXT        NOT NULL CHECK (length(route) > 0),
    -- The query string, without its leading '?'.
    query      TEXT        NOT NULL DEFAULT '',
    created_at TIMESTAMPTZ NOT NULL DEFAULT now(),
    updated_at TIMESTAMPTZ NOT NULL DEFAULT now(),

    -- Saving the same name twice is an update, not a second row: the console
    -- offers "save this view" from a page that already has one open, and two
    -- identically named views are indistinguishable in the menu.
    UNIQUE (user_id, route, name)
);

CREATE INDEX IF NOT EXISTS saved_views_by_user ON saved_views (user_id, route, name);
