-- The newest "What's new" entry each person has seen. The entries themselves
-- ship in the console's bundle, so this is the only part the server keeps.
--
-- Nullable on purpose. NULL is an account that has never opened the console,
-- which is told about nothing: a new colleague does not need the history of
-- how the product got here. The accounts that exist today start from 0 instead,
-- because they did live through it and the first entries are written for them.

ALTER TABLE users ADD COLUMN IF NOT EXISTS whats_new_seen INTEGER;

UPDATE users SET whats_new_seen = 0 WHERE whats_new_seen IS NULL;
