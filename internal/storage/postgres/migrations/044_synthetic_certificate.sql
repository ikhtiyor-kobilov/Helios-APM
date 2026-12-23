-- When the checked server's certificate stops being valid. A certificate runs
-- out on a date known months ahead, and until that date every check passes.
ALTER TABLE synthetic_results ADD COLUMN IF NOT EXISTS cert_expires_at timestamptz;
