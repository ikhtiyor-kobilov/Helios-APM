-- Who sees what, per person.
--
-- denied_sections and user_applications only narrow: an account with no rows and
-- an empty list keeps exactly what its role gives it, so this changes nothing for
-- anybody until an administrator chooses to. The applications are stored by name
-- rather than as a list of services, so a service filed under one later is visible
-- without anybody editing the grant.

ALTER TABLE users ADD COLUMN IF NOT EXISTS denied_sections TEXT[] NOT NULL DEFAULT '{}';
ALTER TABLE users ADD COLUMN IF NOT EXISTS preferences JSONB NOT NULL DEFAULT '{}';

CREATE TABLE IF NOT EXISTS user_applications (
    user_id     BIGINT NOT NULL REFERENCES users (id) ON DELETE CASCADE,
    application TEXT   NOT NULL,
    PRIMARY KEY (user_id, application)
);
