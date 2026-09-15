-- A service is protected from the minute it is discovered.
--
-- Until now an instance watched exactly what somebody had configured, and a
-- newly connected service was configured by nobody: no objective, no rule, no
-- page when it fell over. The gap is widest in the first week, which is also
-- when a service is most likely to break. Discovery now writes a small default
-- set — see internal/provision — and these columns are what keep that honest.
--
-- `origin` separates what HELIOS provisioned from what a person committed to.
-- It changes no evaluation: an automatic rule is edited, disabled and deleted
-- exactly like any other. What it buys is a console that can say where a rule
-- came from, and an index that can keep discovery idempotent without
-- constraining the rules people write by hand.
ALTER TABLE slo_definitions ADD COLUMN IF NOT EXISTS origin TEXT NOT NULL DEFAULT 'manual'
    CHECK (origin IN ('manual', 'automatic'));
ALTER TABLE alert_rules ADD COLUMN IF NOT EXISTS origin TEXT NOT NULL DEFAULT 'manual'
    CHECK (origin IN ('manual', 'automatic'));

-- Two rules of the same name watching the same service are a duplicate only
-- when discovery wrote both. A team that deliberately keeps two "Error rate"
-- rules on one service — different windows, different channels — is not doing
-- anything wrong, so the constraint is partial rather than whole-table.
-- slo_definitions already carries UNIQUE (service_name, deployment_env, name),
-- which is the same guarantee, so it needs no second index.
CREATE UNIQUE INDEX IF NOT EXISTS idx_alert_rules_automatic
    ON alert_rules (service_name, deployment_env, name)
    WHERE origin = 'automatic';

-- `provisioned_at` is the record that a service has already had its turn, and
-- it is what makes deletion stick. Without it, an operator who deletes a
-- default they did not want would watch it reappear on the next sighting —
-- which is every ten seconds — and the tool would be arguing with them. It is
-- a timestamp rather than a boolean for the same reason retired_at is: the
-- answer to "when did this happen" belongs in the row.
--
-- A service discovered before this migration keeps NULL and will be
-- provisioned on its next sighting. That is deliberate: an instance upgrading
-- into this feature should get the protection too, not only its next service.
ALTER TABLE service_registry ADD COLUMN IF NOT EXISTS provisioned_at TIMESTAMPTZ;
