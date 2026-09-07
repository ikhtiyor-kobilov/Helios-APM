-- Timeouts on the service graph's edges.
--
-- A dependency that refuses a connection and one that answers too slowly look
-- identical in an error rate, and they are the two halves of nearly every
-- cascade. The edge is where the distinction belongs: the same database can
-- refuse one caller and time another out, and the caller's timeout budget is
-- what decides which.
--
-- The column is added rather than the table rebuilt. Rows written before this
-- migration read as 0, which is honest — nothing measured them — and the
-- timeout rate over a window that spans the upgrade understates rather than
-- invents.
ALTER TABLE helios.service_edges_raw
    ADD COLUMN IF NOT EXISTS is_timeout UInt8 DEFAULT 0;

ALTER TABLE helios.service_edges_1m
    ADD COLUMN IF NOT EXISTS timeouts SimpleAggregateFunction(sum, UInt64) DEFAULT 0;

-- The materialized view has to be replaced rather than altered: its SELECT is
-- fixed at creation, so a new column in the target table is invisible to it
-- until the view is rewritten.
DROP VIEW IF EXISTS helios.service_edges_1m_mv;

CREATE MATERIALIZED VIEW IF NOT EXISTS helios.service_edges_1m_mv TO helios.service_edges_1m AS
SELECT
    toStartOfMinute(timestamp)                            AS ts,
    client_service,
    server_service,
    connection_type,
    deployment_env,
    count()                                               AS calls,
    sum(is_error)                                         AS errors,
    sum(is_timeout)                                       AS timeouts,
    sum(duration_ns)                                      AS duration_sum,
    quantilesTDigestState(0.5, 0.9, 0.95, 0.99)(duration_ns) AS duration_quantiles
FROM helios.service_edges_raw
GROUP BY ts, client_service, server_service, connection_type, deployment_env;
