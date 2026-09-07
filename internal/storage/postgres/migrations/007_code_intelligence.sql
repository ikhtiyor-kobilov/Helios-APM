-- Phase 20: the code intelligence index.
--
-- Five tables plus a run log, and the split between them follows how they are
-- queried rather than how they are produced. Symbols, relations, routes and
-- findings are all written by the same indexer pass, but each is read by a
-- different question: "what is at this line", "what calls this", "where does
-- this route land", "what does this file already break".
--
-- Everything is keyed by repository and stamped with the commit it was derived
-- from. A fact with no commit behind it is unfalsifiable — the file may have
-- been rewritten since — and the whole point of the phase is that a developer
-- can check the claim.

CREATE TABLE IF NOT EXISTS code_repositories (
    id                 BIGSERIAL   PRIMARY KEY,
    name               TEXT        NOT NULL UNIQUE,
    provider           TEXT        NOT NULL
                       CHECK (provider IN ('github', 'gitlab', 'gitlab_self_managed', 'local')),
    url                TEXT        NOT NULL DEFAULT '',
    project_identifier TEXT        NOT NULL DEFAULT '',
    default_branch     TEXT        NOT NULL DEFAULT 'main',
    -- The working tree the indexer parses. Hosted providers need one too: the
    -- parsers read files, not APIs.
    local_path         TEXT        NOT NULL,
    -- The runtime service names this repository builds. An array rather than a
    -- join table: it is read whole on every lookup, never queried across, and
    -- a monorepo lists five names, not five thousand.
    services           TEXT[]      NOT NULL DEFAULT '{}',
    languages          TEXT[]      NOT NULL DEFAULT '{}',
    -- The NAME of an environment variable holding the token. Never the token.
    -- A database dump of this table is not a credential leak, which is the
    -- only property that makes storing repository auth acceptable at all.
    auth_secret_ref    TEXT        NOT NULL DEFAULT '',

    indexing_status    TEXT        NOT NULL DEFAULT 'pending'
                       CHECK (indexing_status IN ('pending', 'indexing', 'ready', 'failed')),
    indexed_commit     TEXT        NOT NULL DEFAULT '',
    indexed_at         TIMESTAMPTZ,
    -- Why the last run failed. A repository stuck at 'failed' with no reason
    -- is a support ticket.
    last_error         TEXT        NOT NULL DEFAULT '',

    created_at         TIMESTAMPTZ NOT NULL DEFAULT now(),
    updated_at         TIMESTAMPTZ NOT NULL DEFAULT now()
);

-- "Which repository builds this service" is the first question every runtime
-- signal asks, and GIN over the array answers it without a scan.
CREATE INDEX IF NOT EXISTS idx_code_repositories_services
    ON code_repositories USING GIN (services);

CREATE TABLE IF NOT EXISTS code_symbols (
    id            BIGSERIAL PRIMARY KEY,
    repository_id BIGINT    NOT NULL REFERENCES code_repositories (id) ON DELETE CASCADE,
    file          TEXT      NOT NULL,
    package       TEXT      NOT NULL DEFAULT '',
    symbol        TEXT      NOT NULL,
    symbol_type   TEXT      NOT NULL,
    receiver      TEXT      NOT NULL DEFAULT '',
    start_line    INT       NOT NULL,
    end_line      INT       NOT NULL DEFAULT 0,
    signature     TEXT      NOT NULL DEFAULT '',
    exported      BOOLEAN   NOT NULL DEFAULT false,
    commit_sha    TEXT      NOT NULL DEFAULT '',
    UNIQUE (repository_id, file, symbol, start_line)
);

-- The two lookups the runtime mapping makes: a line to a symbol, and a name to
-- its declarations.
CREATE INDEX IF NOT EXISTS idx_code_symbols_location
    ON code_symbols (repository_id, file, start_line);
CREATE INDEX IF NOT EXISTS idx_code_symbols_name
    ON code_symbols (repository_id, symbol);

CREATE TABLE IF NOT EXISTS code_relations (
    id            BIGSERIAL PRIMARY KEY,
    repository_id BIGINT    NOT NULL REFERENCES code_repositories (id) ON DELETE CASCADE,
    source_symbol TEXT      NOT NULL,
    target_symbol TEXT      NOT NULL,
    relation_type TEXT      NOT NULL
                  CHECK (relation_type IN ('calls', 'imports', 'implements', 'contains')),
    file          TEXT      NOT NULL DEFAULT '',
    line          INT       NOT NULL DEFAULT 0
);

-- Both directions are walked: down for a code path from an endpoint, up for
-- "which endpoints reach this function".
CREATE INDEX IF NOT EXISTS idx_code_relations_source
    ON code_relations (repository_id, source_symbol, relation_type);
CREATE INDEX IF NOT EXISTS idx_code_relations_target
    ON code_relations (repository_id, target_symbol, relation_type);
CREATE INDEX IF NOT EXISTS idx_code_relations_file
    ON code_relations (repository_id, file);

CREATE TABLE IF NOT EXISTS code_routes (
    id            BIGSERIAL PRIMARY KEY,
    repository_id BIGINT    NOT NULL REFERENCES code_repositories (id) ON DELETE CASCADE,
    method        TEXT      NOT NULL DEFAULT '*',
    route         TEXT      NOT NULL,
    -- The normalised form: /orders/{id}, /orders/:id and /orders/<id> all
    -- store /orders/*, because the runtime reports whichever shape the
    -- instrumentation produced and they are the same endpoint.
    route_shape   TEXT      NOT NULL,
    handler       TEXT      NOT NULL DEFAULT '',
    controller    TEXT      NOT NULL DEFAULT '',
    file          TEXT      NOT NULL,
    line          INT       NOT NULL DEFAULT 0
);

CREATE INDEX IF NOT EXISTS idx_code_routes_shape
    ON code_routes (repository_id, route_shape, method);
CREATE INDEX IF NOT EXISTS idx_code_routes_file
    ON code_routes (repository_id, file);

CREATE TABLE IF NOT EXISTS code_findings (
    id            BIGSERIAL PRIMARY KEY,
    repository_id BIGINT    NOT NULL REFERENCES code_repositories (id) ON DELETE CASCADE,
    -- finding_id is the engine's own stable identity for (rule, file, symbol,
    -- line). It is what makes "this finding is new since the deployment"
    -- answerable across two indexed commits.
    finding_id    TEXT      NOT NULL,
    rule_id       TEXT      NOT NULL,
    rule          TEXT      NOT NULL DEFAULT '',
    severity      TEXT      NOT NULL DEFAULT 'low'
                  CHECK (severity IN ('info', 'low', 'medium', 'high', 'critical')),
    file          TEXT      NOT NULL,
    line          INT       NOT NULL DEFAULT 0,
    function      TEXT      NOT NULL DEFAULT '',
    evidence      TEXT      NOT NULL DEFAULT '',
    explanation   TEXT      NOT NULL DEFAULT '',
    recommendation TEXT     NOT NULL DEFAULT '',
    commit_sha    TEXT      NOT NULL DEFAULT '',
    -- first_seen survives a re-index of an unchanged finding, so "how long has
    -- this been here" is answerable; the upsert below only moves last_seen.
    first_seen    TIMESTAMPTZ NOT NULL DEFAULT now(),
    last_seen     TIMESTAMPTZ NOT NULL DEFAULT now(),
    UNIQUE (repository_id, finding_id)
);

CREATE INDEX IF NOT EXISTS idx_code_findings_location
    ON code_findings (repository_id, file, line);
CREATE INDEX IF NOT EXISTS idx_code_findings_rule
    ON code_findings (repository_id, rule_id, severity);

CREATE TABLE IF NOT EXISTS code_hotspots (
    id            BIGSERIAL PRIMARY KEY,
    repository_id BIGINT    NOT NULL REFERENCES code_repositories (id) ON DELETE CASCADE,
    service       TEXT      NOT NULL DEFAULT '',
    file          TEXT      NOT NULL,
    line          INT       NOT NULL DEFAULT 0,
    function      TEXT      NOT NULL DEFAULT '',

    hotspot_score       REAL NOT NULL DEFAULT 0,
    runtime_error_score REAL NOT NULL DEFAULT 0,
    latency_score       REAL NOT NULL DEFAULT 0,
    frequency_score     REAL NOT NULL DEFAULT 0,
    change_score        REAL NOT NULL DEFAULT 0,

    errors        BIGINT      NOT NULL DEFAULT 0,
    executions    BIGINT      NOT NULL DEFAULT 0,
    latency_ns    DOUBLE PRECISION NOT NULL DEFAULT 0,
    last_change   TIMESTAMPTZ,

    -- The window the scores were computed over. A hotspot is a statement about
    -- a period, and one without its period is unreadable a day later.
    window_from   TIMESTAMPTZ NOT NULL,
    window_to     TIMESTAMPTZ NOT NULL,
    computed_at   TIMESTAMPTZ NOT NULL DEFAULT now(),
    UNIQUE (repository_id, service, file, line, window_from, window_to)
);

CREATE INDEX IF NOT EXISTS idx_code_hotspots_score
    ON code_hotspots (repository_id, computed_at DESC, hotspot_score DESC);

CREATE TABLE IF NOT EXISTS code_index_runs (
    id              BIGSERIAL PRIMARY KEY,
    repository_id   BIGINT    NOT NULL REFERENCES code_repositories (id) ON DELETE CASCADE,
    commit_sha      TEXT      NOT NULL,
    previous_commit TEXT      NOT NULL DEFAULT '',
    mode            TEXT      NOT NULL CHECK (mode IN ('full', 'incremental')),
    files_indexed   INT       NOT NULL DEFAULT 0,
    files_skipped   INT       NOT NULL DEFAULT 0,
    symbols         INT       NOT NULL DEFAULT 0,
    findings        INT       NOT NULL DEFAULT 0,
    duration_ms     INT       NOT NULL DEFAULT 0,
    error           TEXT      NOT NULL DEFAULT '',
    started_at      TIMESTAMPTZ NOT NULL DEFAULT now()
);

CREATE INDEX IF NOT EXISTS idx_code_index_runs_repository
    ON code_index_runs (repository_id, started_at DESC);
