-- Static thresholds for one business transaction.
--
-- A transaction is graded against its own history by default: slow is three
-- times its usual median. For the few with a promise attached — a checkout
-- that must answer in 800ms — an operator sets the thresholds instead, and
-- they replace the multiples for that transaction wherever it is graded.
--
-- Milliseconds, because that is what an operator types and what the ladder
-- the counts are kept against is written in. The ordering is checked here as
-- well as in the API: a row that grades every call as stalled is not one any
-- path should be able to write.
CREATE TABLE IF NOT EXISTS transaction_thresholds (
    service_name  TEXT        NOT NULL,
    name          TEXT        NOT NULL,
    slow_ms       INTEGER     NOT NULL CHECK (slow_ms > 0),
    very_slow_ms  INTEGER     NOT NULL,
    stalled_ms    INTEGER     NOT NULL CHECK (stalled_ms <= 600000),
    updated_by    BIGINT      REFERENCES users (id) ON DELETE SET NULL,
    updated_at    TIMESTAMPTZ NOT NULL DEFAULT now(),
    PRIMARY KEY (service_name, name),
    CHECK (very_slow_ms > slow_ms AND stalled_ms > very_slow_ms)
);
