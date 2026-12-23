-- The WhatsApp username (without @) a contact was added by; '' if added by number. Such a member
-- may have a LID as its jid and no pn: the phone number is not known.
ALTER TABLE members ADD COLUMN username TEXT NOT NULL DEFAULT '';
