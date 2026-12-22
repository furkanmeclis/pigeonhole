-- Refresh-token reuse detection. Every token belongs to a family: the chain of rotations that
-- starts at one approval. A rotated-away refresh token is kept as a tombstone (hash only) until
-- its original expiry; presenting it again revokes the whole family.
ALTER TABLE oauth_tokens ADD COLUMN family_id TEXT NOT NULL DEFAULT '';
CREATE INDEX oauth_tokens_family ON oauth_tokens(family_id);

CREATE TABLE oauth_used_refresh (
  hash TEXT PRIMARY KEY,
  agent_id TEXT NOT NULL REFERENCES agents(id) ON DELETE CASCADE,
  family_id TEXT NOT NULL,
  expires_at INTEGER NOT NULL
);
CREATE INDEX oauth_used_refresh_expires ON oauth_used_refresh(expires_at);
