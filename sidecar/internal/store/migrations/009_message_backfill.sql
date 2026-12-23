-- 1 for messages fetched from the phone on request (fetch_history). They are older than what the
-- monitors already saw, so a replay from a cursor leaves them out; get_history returns them.
ALTER TABLE messages ADD COLUMN backfill INTEGER NOT NULL DEFAULT 0;
