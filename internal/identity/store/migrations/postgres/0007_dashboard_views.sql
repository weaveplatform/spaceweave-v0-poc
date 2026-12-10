CREATE TABLE identity_dashboard_views (
  person_id TEXT PRIMARY KEY REFERENCES identity_users (id) ON DELETE CASCADE,
  version   BIGINT NOT NULL CHECK (version > 0),
  layout    TEXT
);
