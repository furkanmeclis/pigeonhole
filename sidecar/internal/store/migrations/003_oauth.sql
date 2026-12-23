-- Agents connected by approval (OAuth / device flow) instead of a copied token.
-- auth: 'token' (manual, shown once) | 'oauth' (authorization code + PKCE) | 'device' (stdio bridge)
-- client: the name the client reported at registration (untrusted, display only).
ALTER TABLE agents ADD COLUMN auth TEXT NOT NULL DEFAULT 'token';
ALTER TABLE agents ADD COLUMN client TEXT NOT NULL DEFAULT '';

-- Dynamically registered OAuth clients (RFC 7591). Public clients only: no secrets.
CREATE TABLE oauth_clients (
  id TEXT PRIMARY KEY,
  name TEXT NOT NULL,
  redirect_uris TEXT NOT NULL, -- JSON array of exact loopback redirect URIs
  created_at INTEGER NOT NULL
);

-- Access and refresh tokens; only their SHA-256 is stored.
CREATE TABLE oauth_tokens (
  hash TEXT PRIMARY KEY,
  kind TEXT NOT NULL CHECK (kind IN ('access','refresh')),
  agent_id TEXT NOT NULL REFERENCES agents(id) ON DELETE CASCADE,
  client_id TEXT NOT NULL DEFAULT '',
  expires_at INTEGER NOT NULL,
  created_at INTEGER NOT NULL
);
CREATE INDEX oauth_tokens_agent ON oauth_tokens(agent_id);
CREATE INDEX oauth_tokens_expires ON oauth_tokens(expires_at);
