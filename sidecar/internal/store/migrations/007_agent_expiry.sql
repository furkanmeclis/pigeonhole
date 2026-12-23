-- Time-limited agent access: when expires_at (unix ms) passes, the agent is revoked. NULL = no limit.
ALTER TABLE agents ADD COLUMN expires_at INTEGER;
CREATE INDEX agents_expires ON agents(expires_at) WHERE expires_at IS NOT NULL AND revoked_at IS NULL;
