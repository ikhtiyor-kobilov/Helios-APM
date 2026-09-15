-- What a node on the service map actually *is*.
--
-- The rollups know a name, a call count and an error rate. They do not know
-- that `orders-api` is a Go process and `orders` is a PostgreSQL database, and
-- that is the first thing a person reading the map asks — a circle with a name
-- beside it is a name, not a picture of a system.
--
-- The facts are already in the spans: `telemetry.sdk.language` on every
-- instrumented service's resource, `db.system` and `messaging.system` on every
-- outbound call to something that never reports for itself. What is missing is
-- somewhere cheap to read them from. Scanning spans for them on every map poll
-- would be the one unbounded query on the page.
--
-- So they are rolled up the same way everything else here is: one row per
-- name, per environment, written by materialized views at insert time. The
-- table is one row per service and per database — tens of rows, not millions —
-- and every column is `max` over a value that is '' when the span did not
-- carry it, which is the same trick trace_index uses to let a real value win a
-- merge against an absent one.
CREATE TABLE IF NOT EXISTS helios.entity_facets
(
    name            LowCardinality(String),
    deployment_env  LowCardinality(String),

    -- 'service' where something reported for itself, '' where the only
    -- evidence is a call made to it. max() means one server span is enough to
    -- promote a name out of infrastructure for good.
    kind            SimpleAggregateFunction(max, String),

    -- What it is built on: the db.system or messaging.system of the calls made
    -- to it, for a node that never reports; empty for a service, whose
    -- equivalent is its language.
    technology      SimpleAggregateFunction(max, String),

    -- What it is written in, and what it is running on. Both come off the
    -- resource, so they describe the process rather than one call.
    language        SimpleAggregateFunction(max, String),
    runtime         SimpleAggregateFunction(max, String),
    runtime_version SimpleAggregateFunction(max, String),
    sdk             SimpleAggregateFunction(max, String),

    last_seen       SimpleAggregateFunction(max, DateTime)
)
ENGINE = AggregatingMergeTree
-- No partitioning: the whole table is smaller than one granule of spans, and a
-- partition per month would mean a service's identity was re-learned every
-- first of the month from whatever span happened to land first.
PARTITION BY tuple()
ORDER BY (name, deployment_env)
-- No TTL either. Every other table here expires because it grows with traffic;
-- this one grows with the number of services, and a row is a few dozen bytes.
-- Expiring it would mean a service that went quiet over a long weekend lost its
-- icon, which is the opposite of what the column is for: the map has to be able
-- to say what a silent node *was*. A purge deletes these rows by name, which is
-- the only way a name should ever leave.
SETTINGS index_granularity = 8192;

-- A service is a name that reported for itself. Server and consumer spans
-- only: an outbound span carries the caller's own resource, so counting it
-- here would say nothing new, and a client-only process is not a node the map
-- draws.
CREATE MATERIALIZED VIEW IF NOT EXISTS helios.entity_facets_service_mv TO helios.entity_facets AS
SELECT
    toString(s.service_name)                                  AS name,
    s.deployment_env                                          AS deployment_env,
    'service'                                                 AS kind,
    ''                                                        AS technology,
    max(s.resource_attrs['telemetry.sdk.language'])           AS language,
    max(s.resource_attrs['process.runtime.name'])             AS runtime,
    max(s.resource_attrs['process.runtime.version'])          AS runtime_version,
    max(s.resource_attrs['telemetry.sdk.name'])               AS sdk,
    max(toDateTime(s.timestamp))                              AS last_seen
FROM helios.spans AS s
WHERE s.span_kind IN ('server', 'consumer')
GROUP BY name, deployment_env;

-- A database, a broker or a cache is a name that only ever appears as the far
-- end of somebody else's call.
--
-- The name has to be resolved exactly as servicegraph.peerName resolves it, or
-- the row lands under a name no node on the map carries and the icon never
-- appears. peer.service first, then the system, which is why a node is called
-- `postgresql` when nobody set peer.service and `orders-db` when somebody did.
CREATE MATERIALIZED VIEW IF NOT EXISTS helios.entity_facets_peer_mv TO helios.entity_facets AS
SELECT
    if(s.peer_service != '', toString(s.peer_service),
    if(s.db_system != '', toString(s.db_system),
    if(s.messaging_system != '', toString(s.messaging_system),
       toString(s.rpc_service))))                             AS name,
    s.deployment_env                                          AS deployment_env,
    ''                                                        AS kind,
    max(if(s.db_system != '', toString(s.db_system),
        if(s.messaging_system != '', toString(s.messaging_system),
           toString(s.rpc_system))))                          AS technology,
    ''                                                        AS language,
    ''                                                        AS runtime,
    ''                                                        AS runtime_version,
    ''                                                        AS sdk,
    max(toDateTime(s.timestamp))                              AS last_seen
FROM helios.spans AS s
WHERE s.span_kind IN ('client', 'producer')
GROUP BY name, deployment_env
HAVING name != '';

-- Backfill from the spans that are still on disk.
--
-- Without it, an instance upgraded into this migration draws every existing
-- node blank until that service happens to send its next span — and a node
-- that went quiet last week never gets an icon at all, which is exactly the
-- case the table exists to cover. Spans live seven days, so the scan is
-- bounded, and `max` over every column means a backfilled row and a row the
-- view writes a second later merge into one rather than conflicting.
--
-- Both statements repeat their view's SELECT exactly. A difference between the
-- two would show up as a node whose icon changed the day the backfill aged
-- out, which is close to unfindable.
INSERT INTO helios.entity_facets
SELECT
    toString(s.service_name)                                  AS name,
    s.deployment_env                                          AS deployment_env,
    'service'                                                 AS kind,
    ''                                                        AS technology,
    max(s.resource_attrs['telemetry.sdk.language'])           AS language,
    max(s.resource_attrs['process.runtime.name'])             AS runtime,
    max(s.resource_attrs['process.runtime.version'])          AS runtime_version,
    max(s.resource_attrs['telemetry.sdk.name'])               AS sdk,
    max(toDateTime(s.timestamp))                              AS last_seen
FROM helios.spans AS s
WHERE s.span_kind IN ('server', 'consumer')
GROUP BY name, deployment_env;

INSERT INTO helios.entity_facets
SELECT
    if(s.peer_service != '', toString(s.peer_service),
    if(s.db_system != '', toString(s.db_system),
    if(s.messaging_system != '', toString(s.messaging_system),
       toString(s.rpc_service))))                             AS name,
    s.deployment_env                                          AS deployment_env,
    ''                                                        AS kind,
    max(if(s.db_system != '', toString(s.db_system),
        if(s.messaging_system != '', toString(s.messaging_system),
           toString(s.rpc_system))))                          AS technology,
    ''                                                        AS language,
    ''                                                        AS runtime,
    ''                                                        AS runtime_version,
    ''                                                        AS sdk,
    max(toDateTime(s.timestamp))                              AS last_seen
FROM helios.spans AS s
WHERE s.span_kind IN ('client', 'producer')
GROUP BY name, deployment_env
HAVING name != '';
