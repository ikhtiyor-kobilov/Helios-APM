-- The timeout budgets the indexed source states at its outbound calls.
--
-- A separate table rather than a column on code_findings, because a configured
-- timeout is not a defect: it is correct code, and the number only becomes
-- evidence once a dependency's measured p99 is put beside it. The playbook's
-- strongest condition — "the dependency's p99 exceeds the caller's own
-- timeout" — was unevaluable until this row existed, because nothing else in
-- the pipeline knows what the caller was willing to wait.
--
-- Only calls whose budget the source states its unit for are stored. A row
-- here is a fact a developer can check at the file and line it names.

CREATE TABLE IF NOT EXISTS code_call_budgets (
    id            BIGSERIAL PRIMARY KEY,
    repository_id BIGINT    NOT NULL REFERENCES code_repositories (id) ON DELETE CASCADE,
    file          TEXT      NOT NULL,
    line          INT       NOT NULL DEFAULT 0,
    symbol        TEXT      NOT NULL DEFAULT '',
    callee        TEXT      NOT NULL DEFAULT '',
    -- The call kind the parser classified: http, db, cache, queue. It is what
    -- joins a budget to the runtime's own connection type for an edge.
    call_kind     TEXT      NOT NULL DEFAULT '',
    timeout_ms    DOUBLE PRECISION NOT NULL CHECK (timeout_ms > 0),
    commit_sha    TEXT      NOT NULL DEFAULT '',
    UNIQUE (repository_id, file, line, callee)
);

-- The two reads: every budget of a kind, for the caller-wide maximum, and the
-- budgets in one file, for a proof at a location.
CREATE INDEX IF NOT EXISTS idx_code_call_budgets_kind
    ON code_call_budgets (repository_id, call_kind, timeout_ms DESC);
CREATE INDEX IF NOT EXISTS idx_code_call_budgets_file
    ON code_call_budgets (repository_id, file, line);
