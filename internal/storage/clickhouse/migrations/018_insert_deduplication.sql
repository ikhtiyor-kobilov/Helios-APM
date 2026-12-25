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

ALTER TABLE sirius.spans MODIFY SETTING non_replicated_deduplication_window = 1000;
ALTER TABLE sirius.logs MODIFY SETTING non_replicated_deduplication_window = 1000;
ALTER TABLE sirius.metrics MODIFY SETTING non_replicated_deduplication_window = 1000;
ALTER TABLE sirius.service_edges_raw MODIFY SETTING non_replicated_deduplication_window = 1000;

ALTER TABLE sirius.trace_index MODIFY SETTING non_replicated_deduplication_window = 1000;
ALTER TABLE sirius.service_ops_1m MODIFY SETTING non_replicated_deduplication_window = 1000;
ALTER TABLE sirius.service_ops_1h MODIFY SETTING non_replicated_deduplication_window = 1000;
ALTER TABLE sirius.service_edges_1m MODIFY SETTING non_replicated_deduplication_window = 1000;
ALTER TABLE sirius.service_edges_1h MODIFY SETTING non_replicated_deduplication_window = 1000;
ALTER TABLE sirius.slo_events_1m MODIFY SETTING non_replicated_deduplication_window = 1000;
ALTER TABLE sirius.slo_events_1h MODIFY SETTING non_replicated_deduplication_window = 1000;
ALTER TABLE sirius.transactions_1m MODIFY SETTING non_replicated_deduplication_window = 1000;
ALTER TABLE sirius.transactions_1h MODIFY SETTING non_replicated_deduplication_window = 1000;
ALTER TABLE sirius.instances_1m MODIFY SETTING non_replicated_deduplication_window = 1000;
ALTER TABLE sirius.entity_facets MODIFY SETTING non_replicated_deduplication_window = 1000;
ALTER TABLE sirius.log_patterns_1m MODIFY SETTING non_replicated_deduplication_window = 1000;
ALTER TABLE sirius.metric_series MODIFY SETTING non_replicated_deduplication_window = 1000;
