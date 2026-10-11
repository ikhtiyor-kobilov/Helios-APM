-- Transaction detection: which transactions are not business transactions.
--
-- The SDK names the spans and the rollup keeps every entry point it is sent,
-- so a health check polled every fifteen seconds is the busiest transaction an
-- application has. It is never what a customer did. A rule here takes it out
-- of the transaction list and out of what transaction health rules judge; the
-- telemetry is untouched.
--
-- service_name is empty for a rule that applies to every service. The pair is
-- unique so that excluding the same thing twice from the console is a no-op
-- rather than a second row nobody can tell from the first.
CREATE TABLE IF NOT EXISTS transaction_rules (
    id           BIGSERIAL   PRIMARY KEY,
    service_name TEXT        NOT NULL DEFAULT '',
    pattern      TEXT        NOT NULL CHECK (length(pattern) BETWEEN 1 AND 512),
    note         TEXT        NOT NULL DEFAULT '',
    created_by   BIGINT      REFERENCES users (id) ON DELETE SET NULL,
    created_at   TIMESTAMPTZ NOT NULL DEFAULT now(),
    UNIQUE (service_name, pattern)
);
