-- Sends held back by quiet hours (owner option "queue"), sent when sending reopens.
-- payload is the request (text, media, target ids); it is wiped once the send is final.
CREATE TABLE send_queue (
  id TEXT PRIMARY KEY,
  agent_id TEXT NOT NULL REFERENCES agents(id) ON DELETE CASCADE,
  tool TEXT NOT NULL,
  chat TEXT NOT NULL,
  payload BLOB NOT NULL,
  size INTEGER NOT NULL DEFAULT 0,
  status TEXT NOT NULL DEFAULT 'pending', -- pending | sending | sent | cancelled | expired | failed
  reason TEXT NOT NULL DEFAULT '',
  created_at INTEGER NOT NULL,
  expires_at INTEGER NOT NULL,
  updated_at INTEGER NOT NULL
);
CREATE INDEX send_queue_status ON send_queue(status, created_at);
