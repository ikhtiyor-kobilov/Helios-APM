-- Error detection: which failures are not errors.
--
-- The SDK sets a span's status by convention: an HTTP client marks every 404
-- it receives as an error, whatever the application meant by asking. A rule
-- here names such a failure once — an HTTP status or class, or an exception
-- type — and the collector stores the matching spans as not failed, with the
-- rule's id on them (span attribute helios.error.rule).
--
-- service_name is empty for a rule that applies to every service. The triple
-- is unique so that saving the same rule twice from the console is a no-op.
CREATE TABLE IF NOT EXISTS error_rules (
    id           BIGSERIAL   PRIMARY KEY,
    service_name TEXT        NOT NULL DEFAULT '',
    kind         TEXT        NOT NULL CHECK (kind IN ('http_status', 'exception')),
    match        TEXT        NOT NULL CHECK (length(match) BETWEEN 1 AND 256),
    note         TEXT        NOT NULL DEFAULT '',
    created_by   BIGINT      REFERENCES users (id) ON DELETE SET NULL,
    created_at   TIMESTAMPTZ NOT NULL DEFAULT now(),
    UNIQUE (service_name, kind, match)
);
