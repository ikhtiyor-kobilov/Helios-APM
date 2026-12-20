-- A silence that is a planned outage: while it is in force the rules it
-- covers are not evaluated, so no incident opens for a service stopped on
-- purpose. False for every silence made before, which keep only quiet.
--
-- time_zone is the IANA zone a weekly window's wall-clock times are read in;
-- empty keeps the old meaning, the instance's own zone.

ALTER TABLE silences ADD COLUMN IF NOT EXISTS maintenance BOOLEAN NOT NULL DEFAULT false;
ALTER TABLE silences ADD COLUMN IF NOT EXISTS time_zone TEXT NOT NULL DEFAULT '';
