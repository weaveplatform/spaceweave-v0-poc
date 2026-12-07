-- Role assignments become the one way anything is granted: each has an id,
-- so a decision can say which one allowed it, and may start or end on a
-- date. scope is "org" or "<site|building|floor>:<id>", and cascades down
-- the place tree.
ALTER TABLE identity_role_assignments ADD COLUMN id TEXT;
ALTER TABLE identity_role_assignments ADD COLUMN valid_from BIGINT;
ALTER TABLE identity_role_assignments ADD COLUMN valid_until BIGINT;
ALTER TABLE identity_role_assignments ADD COLUMN created_at BIGINT NOT NULL DEFAULT 0;
ALTER TABLE identity_role_assignments ADD COLUMN created_by TEXT NOT NULL DEFAULT '';
UPDATE identity_role_assignments
	SET id = 'asg_' || substr(md5(random()::text || principal_type || principal_id || role_id || scope), 1, 16);
ALTER TABLE identity_role_assignments ALTER COLUMN id SET NOT NULL;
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
