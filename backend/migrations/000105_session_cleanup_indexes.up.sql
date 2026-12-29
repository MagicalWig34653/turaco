-- Both predicates of the session cleanup job (platform.authentication.purge).
CREATE INDEX IF NOT EXISTS sessions_absolute_expiry_idx ON platform.sessions(absolute_expires_at);
CREATE INDEX IF NOT EXISTS sessions_revoked_idx ON platform.sessions(revoked_at) WHERE revoked_at IS NOT NULL;
