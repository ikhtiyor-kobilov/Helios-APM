-- Real user monitoring was taken out of HELIOS (2026-12-02): it made the
-- system bigger than it should be. 021 stays as it was, because a migration
-- that has run is never edited; this one removes what it made.
DROP TABLE IF EXISTS helios.rum_events;
