-- A promise can now be made about a transaction, not only about a service.
--
-- The arithmetic is the reason. Eight services each holding 99.9% multiply out
-- to 99.2% for a checkout that crosses all eight — one failure in a hundred
-- and twenty — and every one of those eight service objectives is met while it
-- happens. An SLO that can only name a service can only ever promise something
-- nobody asked for.
--
-- `subject` says which. It changes where the counts are read from and nothing
-- else: a transaction objective is counted from the transactions_1m rollup,
-- keyed by the entry point in `service_name` and the transaction's name in
-- `operation`, and a service objective is counted exactly as it was before.
--
-- The default is 'service' because that is what every row written until now
-- meant, and a promise people are already freezing releases on must not change
-- meaning because a column appeared underneath it.
ALTER TABLE slo_definitions ADD COLUMN IF NOT EXISTS subject TEXT NOT NULL DEFAULT 'service'
    CHECK (subject IN ('service', 'transaction'));

-- A transaction objective with no transaction named would measure every
-- transaction entering through that service, which is the service objective
-- next to it wearing a different name. Validation in Go says the same thing;
-- this is the half of it that survives somebody writing to the database by
-- hand.
ALTER TABLE slo_definitions DROP CONSTRAINT IF EXISTS slo_definitions_transaction_is_named;
ALTER TABLE slo_definitions ADD CONSTRAINT slo_definitions_transaction_is_named
    CHECK (subject <> 'transaction' OR operation <> '');
