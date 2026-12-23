-- The deploy watcher records its messages as 'deploy' and the console offers
-- PagerDuty and Opsgenie channels, but neither was ever added to the
-- constraints: the receipt was refused and the channel could not be saved.
ALTER TABLE notification_deliveries DROP CONSTRAINT IF EXISTS notification_deliveries_notification_check;
ALTER TABLE notification_deliveries ADD CONSTRAINT notification_deliveries_notification_check
    CHECK (notification IN ('firing', 'resolved', 'escalation', 'reminder', 'test', 'deploy'));

ALTER TABLE notification_channels DROP CONSTRAINT IF EXISTS notification_channels_kind_check;
ALTER TABLE notification_channels ADD CONSTRAINT notification_channels_kind_check
    CHECK (kind IN ('webhook', 'slack', 'email', 'telegram', 'pagerduty', 'opsgenie'));
