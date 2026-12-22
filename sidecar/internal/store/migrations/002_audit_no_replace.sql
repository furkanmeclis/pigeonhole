-- Block INSERT OR REPLACE from overwriting an existing audit row
-- (REPLACE deletes the old row without firing the delete trigger).
CREATE TRIGGER audit_no_replace BEFORE INSERT ON audit
WHEN NEW.id IS NOT NULL AND EXISTS (SELECT 1 FROM audit WHERE id = NEW.id)
BEGIN
  SELECT RAISE(ABORT, 'audit is append-only');
END;
