-- A transaction is named after what was asked for, not after which one.
--
-- `GET /orders/8412` and `GET /orders/8413` are the same transaction. Almost
-- every HTTP instrumentation emits the second form when it cannot see a route
-- template — no framework router, a hand-rolled handler, a path parameter the
-- agent does not recognise — and the consequence is not cosmetic:
--
--   * the rollup grows a row per minute per distinct URL, so a table sized by
--     the number of endpoints becomes one sized by the number of orders;
--   * every one of those rows has a handful of calls, so nothing has a
--     percentile worth reading;
--   * the transaction panel lists a thousand things that happened once, and
--     the checkout that matters is not among them;
--   * an objective cannot be attached to any of it, because the name it would
--     name will never be seen again.
--
-- So the rollup's key is the normalized name. The identifiers are replaced
-- segment by segment rather than by a regular expression over the whole
-- string, because a path is a list of segments and only a whole segment is an
-- identifier: `/v2/orders` keeps its `v2`, and `/orders/2` does not.
--
-- The raw name is untouched everywhere else. A trace still shows exactly what
-- was requested, which is what somebody debugging one order needs; it is only
-- the aggregate that is about the endpoint rather than about the request.
--
-- This expression is duplicated in Go as clickhouse.transactionNameExpr, which
-- applies it to trace_index at read time — the rollup and the trace index have
-- to agree on a transaction's name or the path column joins to nothing. The
-- two must stay in step.

DROP VIEW IF EXISTS helios.transactions_1m_mv;

-- The rows written before this view existed are keyed by the raw name, and
-- there is no way to rewrite a key in place: an AggregatingMergeTree merges by
-- ORDER BY, so a renamed row would be a second row. Emptying the table and
-- backfilling it from the spans still on disk is the only way the two halves
-- of the window agree, and at seven days of spans it costs one scan.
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
WHERE empty(parent_span_id)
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
WHERE empty(parent_span_id) AND timestamp < toStartOfMinute(now())
GROUP BY ts, service, name, deployment_env;
