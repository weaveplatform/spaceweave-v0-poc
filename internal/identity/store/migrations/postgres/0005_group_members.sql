-- When a person joined a group, for the group's member list. Memberships
-- made before this column existed have none and show as unknown.
ALTER TABLE identity_role_assignments ADD COLUMN added_at BIGINT;
