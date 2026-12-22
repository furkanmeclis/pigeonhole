-- The report and retention read the audit log by time.
CREATE INDEX IF NOT EXISTS audit_ts ON audit(ts);
