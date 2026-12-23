CREATE TABLE transcripts (
  chat_jid TEXT NOT NULL,
  id TEXT NOT NULL,
  kind TEXT NOT NULL,                 -- audio | video
  status TEXT NOT NULL,               -- pending | done | failed | cancelled
  body TEXT NOT NULL DEFAULT '{}',    -- JSON of model.Transcript
  keyframe_dir TEXT NOT NULL DEFAULT '',
  created_at INTEGER NOT NULL,
  updated_at INTEGER NOT NULL,
  PRIMARY KEY (chat_jid, id),
  FOREIGN KEY (chat_jid, id) REFERENCES messages(chat_jid, id) ON DELETE CASCADE
);
CREATE INDEX transcripts_status ON transcripts(status);
