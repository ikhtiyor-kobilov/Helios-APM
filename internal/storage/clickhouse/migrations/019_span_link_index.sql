-- The trace page asks which spans in other traces link to the one on screen:
-- the consumers of what it published. That is has(link_trace_id, ?) over the
-- hour after the trace, and without an index it reads every span of that hour.
--
-- A bloom filter over the array skips the granules that hold no link to the
-- trace, which is nearly all of them. Parts written from now on carry it;
-- older parts are read in full until they merge, which is slower but still
-- correct. MATERIALIZE INDEX would rewrite every part of the table at once,
-- which is not a migration's call to make on a running system.

ALTER TABLE helios.spans ADD INDEX IF NOT EXISTS idx_link_trace_id link_trace_id TYPE bloom_filter(0.01) GRANULARITY 1;
