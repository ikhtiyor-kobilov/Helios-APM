-- How an alert ends, and how often an untaken one is repeated.
--
-- resolve_after_seconds is For's mirror image: the condition has to stay
-- clear this long before the alert resolves, so a flapping series is one
-- alert and one incident instead of a pair of messages per flap. clear_since
-- is when the current recovery began.
--
-- repeat_every_seconds re-sends a firing alert nobody acknowledged. Zero, the
-- default, says it once — what every rule did before.
--
-- The rules SIRIUS provisioned itself get both: they are SIRIUS's opinion,
-- and on the day this was written half their incidents lasted under ten
-- minutes and the longest-firing ones had been announced exactly once.

ALTER TABLE alert_rules ADD COLUMN IF NOT EXISTS resolve_after_seconds INTEGER NOT NULL DEFAULT 0
    CHECK (resolve_after_seconds >= 0);
ALTER TABLE alert_rules ADD COLUMN IF NOT EXISTS repeat_every_seconds INTEGER NOT NULL DEFAULT 0
    CHECK (repeat_every_seconds >= 0);
ALTER TABLE alert_state ADD COLUMN IF NOT EXISTS clear_since TIMESTAMPTZ;

UPDATE alert_rules SET
    resolve_after_seconds = 300,
    repeat_every_seconds = CASE severity WHEN 'critical' THEN 14400 ELSE 86400 END
WHERE origin = 'automatic' AND resolve_after_seconds = 0 AND repeat_every_seconds = 0;

ALTER TABLE notification_deliveries DROP CONSTRAINT IF EXISTS notification_deliveries_notification_check;
ALTER TABLE notification_deliveries ADD CONSTRAINT notification_deliveries_notification_check
    CHECK (notification IN ('firing', 'resolved', 'escalation', 'reminder', 'test'));
