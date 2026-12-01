-- Password sign-in can be turned off for everyone but administrators once
-- people sign in through a provider.
ALTER TABLE identity_settings ADD COLUMN local_sign_in INTEGER NOT NULL DEFAULT 1;

-- Where a role came from: direct, given by an administrator, or idp, given
-- by a provider's group mapping and worked out again at each sign-in.
ALTER TABLE identity_role_assignments ADD COLUMN origin TEXT NOT NULL DEFAULT 'direct';

-- Single sign-on providers. config is the provider's settings as JSON; the
-- client secret is kept apart so nothing that reads the settings sees it.
CREATE TABLE identity_providers (
	id            TEXT    PRIMARY KEY,
	kind          TEXT    NOT NULL,
	name          TEXT    NOT NULL,
	name_key      TEXT    NOT NULL UNIQUE,
	enabled       INTEGER NOT NULL,
	config        TEXT    NOT NULL,
	client_secret TEXT    NOT NULL,
	created_at    BIGINT  NOT NULL,
	version       INTEGER NOT NULL
);

-- Which account a provider's subject signs in to. A subject is the
-- provider's lasting id for someone; an email address can change hands.
CREATE TABLE identity_links (
	provider_id TEXT   NOT NULL REFERENCES identity_providers (id) ON DELETE CASCADE,
	subject     TEXT   NOT NULL,
	user_id     TEXT   NOT NULL REFERENCES identity_users (id) ON DELETE CASCADE,
	created_at  BIGINT NOT NULL,
	PRIMARY KEY (provider_id, subject)
);
CREATE INDEX identity_links_user ON identity_links (user_id);

-- Sign-ins begun at a provider and not yet back, by the digest of the
-- secret in the browser's cookie. Each is used once.
CREATE TABLE identity_sso_attempts (
	digest      TEXT   PRIMARY KEY,
	provider_id TEXT   NOT NULL,
	state       TEXT   NOT NULL,
	nonce       TEXT   NOT NULL,
	verifier    TEXT   NOT NULL,
	redirect    TEXT   NOT NULL,
	next        TEXT   NOT NULL,
	created_at  BIGINT NOT NULL
);
