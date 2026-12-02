-- Dashboards and saved views were taken out of HELIOS (2026-12-02, a826216):
-- they made the console bigger without helping anybody find why something
-- broke. 008 and 010 stay as they were, because a migration that has run is
-- never edited; this one removes what they made. dashboard_panels goes with
-- dashboards in the same statement, so the foreign key between them is no
-- question of order.
DROP TABLE IF EXISTS dashboard_panels, dashboards, saved_views;
