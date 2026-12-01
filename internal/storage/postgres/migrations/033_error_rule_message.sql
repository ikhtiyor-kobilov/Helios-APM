-- Error detection: an exception rule can also require a message.
--
-- a classic APM's ignore rule names an exception type and, optionally, a "match
-- condition for exception message", read from the root exception: a
-- RuntimeException is expected when it wraps "invalid format", and an error
-- with any other message. Empty means any message, as every rule before this
-- one. Part of what makes a rule the same rule, so a type with two expected
-- messages is two rules.
ALTER TABLE error_rules ADD COLUMN IF NOT EXISTS message TEXT NOT NULL DEFAULT ''
    CHECK (length(message) <= 256);

ALTER TABLE error_rules DROP CONSTRAINT IF EXISTS error_rules_service_name_kind_match_key;
CREATE UNIQUE INDEX IF NOT EXISTS error_rules_service_kind_match_message
    ON error_rules (service_name, kind, match, message);
