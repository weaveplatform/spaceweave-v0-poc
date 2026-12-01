-- People who can sign in. Times are Unix milliseconds in every table, so
-- PostgreSQL and SQLite read and compare them alike.
CREATE TABLE identity_users (
	id              TEXT    PRIMARY KEY,
	email           TEXT    NOT NULL UNIQUE,
	name            TEXT    NOT NULL,
	status          TEXT    NOT NULL,
	source          TEXT    NOT NULL,
	external_id     TEXT,
	password_hash   TEXT,
	failed_logins   INTEGER NOT NULL DEFAULT 0,
	locked_until    BIGINT,
	last_sign_in_at BIGINT,
	created_at      BIGINT  NOT NULL,
	updated_at      BIGINT  NOT NULL,
	version         INTEGER NOT NULL
);

-- Custom roles; the built-in ones are in code and never stored.
CREATE TABLE identity_roles (
	id           TEXT    PRIMARY KEY,
	name         TEXT    NOT NULL,
	name_key     TEXT    NOT NULL UNIQUE,
	description  TEXT    NOT NULL,
	capabilities TEXT    NOT NULL,
	created_at   BIGINT  NOT NULL,
	version      INTEGER NOT NULL
);

-- Who holds which role, where. principal_type is user now and group once
-- groups are provisioned; scope is org until roles can be held for one
-- site, building or floor.
CREATE TABLE identity_role_assignments (
	principal_type TEXT NOT NULL,
	principal_id   TEXT NOT NULL,
	role_id        TEXT NOT NULL,
	scope          TEXT NOT NULL,
	PRIMARY KEY (principal_type, principal_id, role_id, scope)
);

-- Browser sessions, by the digest of the cookie's secret.
CREATE TABLE identity_sessions (
	digest       TEXT   PRIMARY KEY,
	user_id      TEXT   NOT NULL REFERENCES identity_users (id) ON DELETE CASCADE,
	created_at   BIGINT NOT NULL,
	last_used_at BIGINT NOT NULL
);
CREATE INDEX identity_sessions_user ON identity_sessions (user_id);

-- Personal and application tokens, by the digest of their secret.
CREATE TABLE identity_tokens (
	id           TEXT   PRIMARY KEY,
	digest       TEXT   NOT NULL UNIQUE,
	kind         TEXT   NOT NULL,
	name         TEXT   NOT NULL,
	hint         TEXT   NOT NULL,
	owner_id     TEXT   REFERENCES identity_users (id) ON DELETE CASCADE,
	capabilities TEXT   NOT NULL,
	created_by   TEXT   NOT NULL,
	created_at   BIGINT NOT NULL,
	expires_at   BIGINT,
	last_used_at BIGINT
);
CREATE INDEX identity_tokens_owner ON identity_tokens (owner_id);

-- One-time codes: the setup code, invitations and password resets.
CREATE TABLE identity_codes (
	digest     TEXT   PRIMARY KEY,
	purpose    TEXT   NOT NULL,
	user_id    TEXT   REFERENCES identity_users (id) ON DELETE CASCADE,
	created_at BIGINT NOT NULL,
	expires_at BIGINT
);

-- The one row of sign-in settings.
CREATE TABLE identity_settings (
	id                INTEGER PRIMARY KEY CHECK (id = 1),
	anonymous_viewing INTEGER NOT NULL,
	session_idle_ms   BIGINT  NOT NULL,
	session_max_ms    BIGINT  NOT NULL,
	version           INTEGER NOT NULL
);

-- What was changed in identity, and by whom.
CREATE TABLE identity_audit (
	id     BIGINT GENERATED ALWAYS AS IDENTITY PRIMARY KEY,
	at     BIGINT NOT NULL,
	actor  TEXT   NOT NULL,
	action TEXT   NOT NULL,
	target TEXT   NOT NULL,
	detail TEXT   NOT NULL
);
