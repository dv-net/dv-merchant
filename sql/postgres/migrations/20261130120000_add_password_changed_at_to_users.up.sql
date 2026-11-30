-- NULL means the password age is unknown: the user is forced to change the password on the next login.
-- The column is added without a default first, so every existing user gets NULL and must change the password;
-- new users get now() from the default (and from the Create query).
ALTER TABLE users ADD COLUMN IF NOT EXISTS password_changed_at timestamp;
ALTER TABLE users ALTER COLUMN password_changed_at SET DEFAULT now();
