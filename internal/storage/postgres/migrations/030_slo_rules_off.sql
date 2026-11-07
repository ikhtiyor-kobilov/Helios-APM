-- Objectives are gone from the console and the evaluator, so a rule watching one
-- has nothing to evaluate. Switched off and left in place: the definitions and
-- their rows are history somebody may want back, and dropping them is not
-- something a deploy should do on its own.
UPDATE alert_rules SET is_enabled = false WHERE kind = 'slo_burn';
