-- A retried batch is the same batch, and is stored once.
--
-- The writers name every insert with a token computed from its content
-- (dedup.go). ClickHouse drops an insert whose token it has seen among the
-- table's last thousand, and — with
-- deduplicate_blocks_in_dependent_materialized_views — drops the rows the
-- views would have added to the rollups too. Without a window the token is
-- ignored on a table that is not replicated, which is every table here.
--
-- A thousand inserts is a quarter of an hour of the collector's flushes at
-- the busiest; a WAL replay after an outage retries the batches the outage
-- interrupted, which are the last ones each table saw, so the window does not
-- need to span the outage itself.

ALTER TABLE helios.spans MODIFY SETTING non_replicated_deduplication_window = 1000;
ALTER TABLE helios.logs MODIFY SETTING non_replicated_deduplication_window = 1000;
ALTER TABLE helios.metrics MODIFY SETTING non_replicated_deduplication_window = 1000;
ALTER TABLE helios.service_edges_raw MODIFY SETTING non_replicated_deduplication_window = 1000;

ALTER TABLE helios.trace_index MODIFY SETTING non_replicated_deduplication_window = 1000;
ALTER TABLE helios.service_ops_1m MODIFY SETTING non_replicated_deduplication_window = 1000;
ALTER TABLE helios.service_ops_1h MODIFY SETTING non_replicated_deduplication_window = 1000;
ALTER TABLE helios.service_edges_1m MODIFY SETTING non_replicated_deduplication_window = 1000;
ALTER TABLE helios.service_edges_1h MODIFY SETTING non_replicated_deduplication_window = 1000;
ALTER TABLE helios.slo_events_1m MODIFY SETTING non_replicated_deduplication_window = 1000;
ALTER TABLE helios.slo_events_1h MODIFY SETTING non_replicated_deduplication_window = 1000;
ALTER TABLE helios.transactions_1m MODIFY SETTING non_replicated_deduplication_window = 1000;
ALTER TABLE helios.transactions_1h MODIFY SETTING non_replicated_deduplication_window = 1000;
ALTER TABLE helios.instances_1m MODIFY SETTING non_replicated_deduplication_window = 1000;
ALTER TABLE helios.entity_facets MODIFY SETTING non_replicated_deduplication_window = 1000;
ALTER TABLE helios.log_patterns_1m MODIFY SETTING non_replicated_deduplication_window = 1000;
ALTER TABLE helios.metric_series MODIFY SETTING non_replicated_deduplication_window = 1000;
