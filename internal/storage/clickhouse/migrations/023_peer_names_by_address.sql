-- A database or a broker is named by its address before its engine.
--
-- 010 named every unnamed database after db.system, so two PostgreSQL servers
-- were one "postgresql" node whose callers were the union of both. The graph
-- (servicegraph.peerName) and the backend reads (peerNameExpr) now take
-- server.address first, and an HTTP host where no instrumented service ever
-- answered for it; this view has to resolve names the same way or the icon
-- lands under a name no node carries. 010 and 017 stay as they ran: a
-- migration that has run is never edited, so this one replaces their views.
--
-- Rows already written under an engine's name stay. The table keeps no TTL by
-- design, and a row nobody's edge points at is never drawn.
DROP VIEW IF EXISTS sirius.entity_facets_peer_mv;
DROP VIEW IF EXISTS sirius.entity_facets_peer_mv_unsampled;

CREATE MATERIALIZED VIEW IF NOT EXISTS sirius.entity_facets_peer_mv TO sirius.entity_facets AS
SELECT
    multiIf(s.peer_service != '', toString(s.peer_service),
        s.db_system != '', if(s.net_peer_name != '', toString(s.net_peer_name), toString(s.db_system)),
        s.messaging_system != '', if(s.net_peer_name != '', toString(s.net_peer_name), toString(s.messaging_system)),
        s.rpc_system != '', toString(s.rpc_service),
        s.http_method != '', if(s.net_peer_name != '', toString(s.net_peer_name), domain(s.http_url)),
        '')                                                   AS name,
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
FROM sirius.spans AS s
WHERE s.span_kind IN ('client', 'producer')
GROUP BY name, deployment_env
HAVING name != '';

CREATE MATERIALIZED VIEW IF NOT EXISTS sirius.entity_facets_peer_mv_unsampled TO sirius.entity_facets AS
SELECT
    multiIf(s.peer_service != '', toString(s.peer_service),
        s.db_system != '', if(s.net_peer_name != '', toString(s.net_peer_name), toString(s.db_system)),
        s.messaging_system != '', if(s.net_peer_name != '', toString(s.net_peer_name), toString(s.messaging_system)),
        s.rpc_system != '', toString(s.rpc_service),
        s.http_method != '', if(s.net_peer_name != '', toString(s.net_peer_name), domain(s.http_url)),
        '')                                                   AS name,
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
FROM sirius.spans_unsampled AS s
WHERE s.span_kind IN ('client', 'producer')
GROUP BY name, deployment_env
HAVING name != '';

-- Backfill the new names from the spans still on disk, so the nodes the graph
-- draws from now on have their icons before their next call. Same SELECT as
-- the view; max() merges the two.
INSERT INTO sirius.entity_facets
SELECT
    multiIf(s.peer_service != '', toString(s.peer_service),
        s.db_system != '', if(s.net_peer_name != '', toString(s.net_peer_name), toString(s.db_system)),
        s.messaging_system != '', if(s.net_peer_name != '', toString(s.net_peer_name), toString(s.messaging_system)),
        s.rpc_system != '', toString(s.rpc_service),
        s.http_method != '', if(s.net_peer_name != '', toString(s.net_peer_name), domain(s.http_url)),
        '')                                                   AS name,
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
FROM sirius.spans AS s
WHERE s.span_kind IN ('client', 'producer')
GROUP BY name, deployment_env
HAVING name != '';
