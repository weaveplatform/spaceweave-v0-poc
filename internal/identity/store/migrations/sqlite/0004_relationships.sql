-- Every grant is a relationship: object#relation@subject. A role held
-- everywhere is a relationship with the organisation; held on one site,
-- with that site. subject_relation is '' for a person or application and
-- 'member' for everyone in a group. valid_until, when set, ends it.
CREATE TABLE identity_relationships (
	object_type      TEXT   NOT NULL,
	object_id        TEXT   NOT NULL,
	relation         TEXT   NOT NULL,
	subject_type     TEXT   NOT NULL,
	subject_id       TEXT   NOT NULL,
	subject_relation TEXT   NOT NULL,
	valid_until      BIGINT,
	origin           TEXT   NOT NULL,
	created_by       TEXT   NOT NULL,
	created_at       BIGINT NOT NULL,
	PRIMARY KEY (object_type, object_id, relation, subject_type, subject_id, subject_relation)
);
CREATE INDEX identity_relationships_subject ON identity_relationships (subject_type, subject_id);

-- The roles people held everywhere become relationships with the
-- organisation, keeping who gave them.
INSERT INTO identity_relationships (object_type, object_id, relation, subject_type, subject_id,
	subject_relation, valid_until, origin, created_by, created_at)
SELECT 'organisation', 'default', role_id, principal_type, principal_id, '', NULL, origin, 'migration', 0
FROM identity_role_assignments;

-- Anonymous viewing is anyone viewing plans everywhere.
INSERT INTO identity_relationships (object_type, object_id, relation, subject_type, subject_id,
	subject_relation, valid_until, origin, created_by, created_at)
SELECT 'organisation', 'default', 'plans.view', 'anonymous', '*', '', NULL, 'settings', 'migration', 0
FROM identity_settings WHERE anonymous_viewing = 1;

DROP TABLE identity_role_assignments;
