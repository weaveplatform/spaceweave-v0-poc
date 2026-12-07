-- Policies in IAM's grammar. A customer-managed policy keeps up to five
-- versions, one of them the default that is in force; Spaceweave-managed
-- policies live in code, not here. A policy's id is its name.
CREATE TABLE identity_policies (
	id              TEXT    PRIMARY KEY,
	name_key        TEXT    NOT NULL UNIQUE,
	description     TEXT    NOT NULL,
	kind            TEXT    NOT NULL,
	default_version INTEGER NOT NULL,
	next_version    INTEGER NOT NULL,
	created_by      TEXT    NOT NULL,
	created_at      BIGINT  NOT NULL,
	updated_at      BIGINT  NOT NULL
);

CREATE TABLE identity_policy_versions (
	policy_id  TEXT    NOT NULL,
	version    INTEGER NOT NULL,
	document   TEXT    NOT NULL,
	created_by TEXT    NOT NULL,
	created_at BIGINT  NOT NULL,
	PRIMARY KEY (policy_id, version)
);

-- Managed policies attached to a user, group or application token.
CREATE TABLE identity_policy_attachments (
	principal_type TEXT   NOT NULL,
	principal_id   TEXT   NOT NULL,
	policy_id      TEXT   NOT NULL,
	attached_at    BIGINT NOT NULL,
	PRIMARY KEY (principal_type, principal_id, policy_id)
);
CREATE INDEX identity_policy_attachments_policy ON identity_policy_attachments (policy_id);

CREATE TABLE identity_inline_policies (
	principal_type TEXT   NOT NULL,
	principal_id   TEXT   NOT NULL,
	name           TEXT   NOT NULL,
	document       TEXT   NOT NULL,
	updated_at     BIGINT NOT NULL,
	PRIMARY KEY (principal_type, principal_id, name)
);

-- At most one permissions boundary per user or application token.
CREATE TABLE identity_boundaries (
	principal_type TEXT   NOT NULL,
	principal_id   TEXT   NOT NULL,
	policy_id      TEXT   NOT NULL,
	set_at         BIGINT NOT NULL,
	PRIMARY KEY (principal_type, principal_id)
);

-- Guardrail policies, as service control policies, attached to the
-- organisation's or a site's SRN.
CREATE TABLE identity_guardrails (
	policy_id   TEXT   NOT NULL,
	target      TEXT   NOT NULL,
	attached_at BIGINT NOT NULL,
	PRIMARY KEY (policy_id, target)
);

-- When each principal last had a request for each action allowed: the
-- access advisor. Written at most once a minute per row.
CREATE TABLE identity_last_accessed (
	principal_type TEXT   NOT NULL,
	principal_id   TEXT   NOT NULL,
	action         TEXT   NOT NULL,
	at             BIGINT NOT NULL,
	PRIMARY KEY (principal_type, principal_id, action)
);
