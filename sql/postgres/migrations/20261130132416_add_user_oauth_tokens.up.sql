ALTER TABLE users ADD COLUMN IF NOT EXISTS oauth_access_token text;
ALTER TABLE users ADD COLUMN IF NOT EXISTS oauth_refresh_token text;
ALTER TABLE users ADD COLUMN IF NOT EXISTS oauth_access_expires_at timestamp;
