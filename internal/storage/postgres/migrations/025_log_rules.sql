-- Log rules: a count of matching log lines against a threshold.
--
-- Like health rules, the definition fits the existing JSONB column; only the
-- kind constraint has to learn the new name.
ALTER TABLE alert_rules DROP CONSTRAINT IF EXISTS alert_rules_kind_check;
ALTER TABLE alert_rules ADD CONSTRAINT alert_rules_kind_check
    CHECK (kind IN ('slo_burn', 'threshold', 'baseline_deviation', 'heartbeat', 'health', 'log_match'));
