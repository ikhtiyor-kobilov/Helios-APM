-- Diagnostic sessions: every trace of one transaction, for a while.
--
-- The tail sampler keeps what is unusual and a share of the rest; a session
-- tells it to keep every trace whose entry point is this service's
-- transaction until ends_at, whatever its budget says. Rows are kept after
-- they end so the console can say what ran recently and who started it.
--
-- transaction_name is the normalized name the transaction list shows
-- (model.TransactionName), which is what the sampler compares against.
CREATE TABLE IF NOT EXISTS diagnostic_sessions (
    id               BIGSERIAL   PRIMARY KEY,
    service_name     TEXT        NOT NULL CHECK (length(service_name) BETWEEN 1 AND 256),
    transaction_name TEXT        NOT NULL CHECK (length(transaction_name) BETWEEN 1 AND 512),
    note             TEXT        NOT NULL DEFAULT '',
    starts_at        TIMESTAMPTZ NOT NULL DEFAULT now(),
    ends_at          TIMESTAMPTZ NOT NULL,
    created_by       BIGINT      REFERENCES users (id) ON DELETE SET NULL,
    CHECK (ends_at > starts_at)
);

-- The collector asks for what is running, every few seconds.
CREATE INDEX IF NOT EXISTS diagnostic_sessions_ends_at ON diagnostic_sessions (ends_at);
