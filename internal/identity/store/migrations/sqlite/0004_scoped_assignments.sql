-- Role assignments become the one way anything is granted: each has an id,
-- so a decision can say which one allowed it, and may start or end on a
-- date. scope is "org" or "<site|building|floor>:<id>", and cascades down
-- the place tree. SQLite can't add a NOT NULL column without a default, so
-- the unique index is what keeps ids present and distinct.
ALTER TABLE identity_role_assignments ADD COLUMN id TEXT;
ALTER TABLE identity_role_assignments ADD COLUMN valid_from INTEGER;
ALTER TABLE identity_role_assignments ADD COLUMN valid_until INTEGER;
ALTER TABLE identity_role_assignments ADD COLUMN created_at INTEGER NOT NULL DEFAULT 0;
ALTER TABLE identity_role_assignments ADD COLUMN created_by TEXT NOT NULL DEFAULT '';
UPDATE identity_role_assignments SET id = 'asg_' || lower(hex(randomblob(8)));
CREATE UNIQUE INDEX identity_role_assignments_id ON identity_role_assignments (id);
CREATE INDEX identity_role_assignments_role ON identity_role_assignments (role_id);

-- The groups a person was in when they last signed in through a provider,
-- so a role given to a group reaches its members. Empty for people who
-- sign in with a password.
CREATE TABLE identity_group_members (
	group_name TEXT NOT NULL,
	user_id    TEXT NOT NULL REFERENCES identity_users (id) ON DELETE CASCADE,
	PRIMARY KEY (group_name, user_id)
);
CREATE INDEX identity_group_members_user ON identity_group_members (user_id);
