-- The audit log is now the outbox's events (the outbox module's tables),
-- which every module writes, not only identity.
DROP TABLE identity_audit;
