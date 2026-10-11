-- A transaction is a request somebody made, so only an entry point is one.
--
-- 012 counted every span without a parent. That is the same thing for most
-- instrumentations, and not for Next.js, which makes three parentless spans
-- for a single request, each the root of its own trace:
--
--   * "GET /api/health", the server span that answered it;
--   * "middleware GET", an internal span: middleware runs in a trace of its own;
--   * "GET", a server span for a pass over the request that handed it on,
--     closed with next.bubble=true.
--
-- All three were listed as transactions, each with the full call count, so
-- the transactions page said three times the load there was. The view now
-- takes server and consumer roots — what a classic APM calls an entry point — and
-- leaves out a bubbled pass. The collector also records a bubbled pass as
-- internal from now on (otlp.decodeSpan); the attribute test is here for the
-- spans already on disk, which the backfill reads.
--
-- A parentless internal span is a job somebody's code started — a scheduler
-- tick, a script — rather than a request. It stays in Traces; it is not a
-- business transaction.
--
-- The table is emptied and backfilled for the same reason 012 gives: a key
-- cannot be rewritten in place, and the window has to agree with itself.

DROP VIEW IF EXISTS helios.transactions_1m_mv;

TRUNCATE TABLE IF EXISTS helios.transactions_1m;

CREATE MATERIALIZED VIEW IF NOT EXISTS helios.transactions_1m_mv TO helios.transactions_1m AS
SELECT
    toStartOfMinute(timestamp)                               AS ts,
    toString(service_name)                                   AS service,
    arrayStringConcat(arrayMap(part -> multiIf(
        match(part, '^[0-9]+$'),                                                                             '{id}',
        match(part, '^[0-9a-fA-F]{8}-[0-9a-fA-F]{4}-[0-9a-fA-F]{4}-[0-9a-fA-F]{4}-[0-9a-fA-F]{12}$'),        '{uuid}',
        match(part, '^[0-9a-fA-F]{16,}$'),                                                                   '{hash}',
        match(part, '^[^@/ ]+@[^@/ ]+[.][^@/ ]+$'),                                                          '{email}',
        part), splitByChar('/', toString(span_name))), '/')  AS name,
    deployment_env                                           AS deployment_env,
    count()                                                  AS calls,
    countIf(status_code = 'error')                           AS errors,
    sum(duration_ns)                                         AS duration_sum,
    max(duration_ns)                                         AS duration_max,
    quantilesTDigestState(0.5, 0.9, 0.95, 0.99)(duration_ns) AS duration_quantiles,
    sumForEachState(arrayMap(bound -> toUInt64(status_code != 'error' AND duration_ns <= bound),
        [5000000, 10000000, 25000000, 50000000, 75000000, 100000000, 150000000,
         200000000, 250000000, 300000000, 400000000, 500000000, 750000000,
         1000000000, 1500000000, 2000000000, 3000000000, 5000000000, 10000000000])) AS fast
FROM helios.spans
WHERE empty(parent_span_id) AND span_kind IN ('server', 'consumer') AND span_attrs['next.bubble'] != 'true'
GROUP BY ts, service, name, deployment_env;

-- The backfill, repeating the view's SELECT exactly. A difference between the
-- two would show up as a transaction that split in half at the moment the
-- backfill aged out, which is close to unfindable.
INSERT INTO helios.transactions_1m
SELECT
    toStartOfMinute(timestamp)                               AS ts,
    toString(service_name)                                   AS service,
    arrayStringConcat(arrayMap(part -> multiIf(
        match(part, '^[0-9]+$'),                                                                             '{id}',
        match(part, '^[0-9a-fA-F]{8}-[0-9a-fA-F]{4}-[0-9a-fA-F]{4}-[0-9a-fA-F]{4}-[0-9a-fA-F]{12}$'),        '{uuid}',
        match(part, '^[0-9a-fA-F]{16,}$'),                                                                   '{hash}',
        match(part, '^[^@/ ]+@[^@/ ]+[.][^@/ ]+$'),                                                          '{email}',
        part), splitByChar('/', toString(span_name))), '/')  AS name,
    deployment_env                                           AS deployment_env,
    count()                                                  AS calls,
    countIf(status_code = 'error')                           AS errors,
    sum(duration_ns)                                         AS duration_sum,
    max(duration_ns)                                         AS duration_max,
    quantilesTDigestState(0.5, 0.9, 0.95, 0.99)(duration_ns) AS duration_quantiles,
    sumForEachState(arrayMap(bound -> toUInt64(status_code != 'error' AND duration_ns <= bound),
        [5000000, 10000000, 25000000, 50000000, 75000000, 100000000, 150000000,
         200000000, 250000000, 300000000, 400000000, 500000000, 750000000,
         1000000000, 1500000000, 2000000000, 3000000000, 5000000000, 10000000000])) AS fast
FROM helios.spans
WHERE empty(parent_span_id) AND span_kind IN ('server', 'consumer') AND span_attrs['next.bubble'] != 'true'
  AND timestamp < toStartOfMinute(now())
GROUP BY ts, service, name, deployment_env;
