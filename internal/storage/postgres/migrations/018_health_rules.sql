-- Health rules: critical and warning criteria applied across a scope.
--
-- The definition lives in the existing JSONB column like every other kind's;
-- only the constraint on the kind has to learn the new name, or the rule is
-- one nobody can save.
ALTER TABLE alert_rules DROP CONSTRAINT IF EXISTS alert_rules_kind_check;
ALTER TABLE alert_rules ADD CONSTRAINT alert_rules_kind_check
    CHECK (kind IN ('slo_burn', 'threshold', 'baseline_deviation', 'heartbeat', 'health'));
