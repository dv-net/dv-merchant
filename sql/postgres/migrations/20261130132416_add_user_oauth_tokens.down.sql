ALTER TABLE users DROP COLUMN IF EXISTS oauth_access_expires_at;
ALTER TABLE users DROP COLUMN IF EXISTS oauth_refresh_token;
ALTER TABLE users DROP COLUMN IF EXISTS oauth_access_token;
