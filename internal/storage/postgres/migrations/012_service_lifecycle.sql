-- A service can be taken out of the console without being deleted.
--
-- Until now the registry only grew: a service that was decommissioned, renamed
-- or spelled wrong once by a misconfigured collector stayed in every list and
-- every filter for as long as the instance lived, because the only way a row
-- appeared was telemetry arriving and there was no way for one to leave.
--
-- `retired_at` is that way out, and it is a timestamp rather than a boolean so
-- the answer to "when did we stop caring about this" is in the row. Retiring
-- hides a service; it deletes nothing, and clearing the column brings it back
-- exactly as it was. Deleting the data is a second, separate act — see
-- internal/storage/clickhouse/purge.go — and it ends with this row being
-- deleted outright rather than flagged.
--
-- Discovery must not clear it. A retired service that is still sending stays
-- retired, and its last_seen_at keeps moving so an operator can see that it is
-- still talking; RegistryStore.ObserveService is what holds that line.
ALTER TABLE service_registry ADD COLUMN IF NOT EXISTS retired_at TIMESTAMPTZ;

-- Listing the live services is the common read, so the index covers it rather
-- than the rarer question of what has been retired.
CREATE INDEX IF NOT EXISTS idx_service_registry_active
    ON service_registry (last_seen_at DESC)
    WHERE retired_at IS NULL;
