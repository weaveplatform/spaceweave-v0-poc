-- The outbox: every event, written in the transaction of the change it
-- records. sequence is the order events were written in; the relay hands
-- on each one not yet dispatched.
CREATE TABLE events (
	sequence       BIGINT GENERATED ALWAYS AS IDENTITY PRIMARY KEY,
	id             TEXT    NOT NULL UNIQUE,
	type           TEXT    NOT NULL,
	source         TEXT    NOT NULL,
	subject        TEXT    NOT NULL,
	time           BIGINT  NOT NULL,
	actor          TEXT    NOT NULL,
	request_id     TEXT    NOT NULL,
	auth_method    TEXT    NOT NULL,
	source_ip      TEXT    NOT NULL,
	data           TEXT    NOT NULL,
	dispatched_at  BIGINT,
	relay_attempts INTEGER NOT NULL DEFAULT 0,
	relay_after    BIGINT  NOT NULL DEFAULT 0
);

CREATE INDEX events_undispatched ON events (relay_after, sequence) WHERE dispatched_at IS NULL;
CREATE INDEX events_type ON events (type, sequence);
CREATE INDEX events_actor ON events (actor, sequence);
CREATE INDEX events_subject ON events (subject, sequence);
CREATE INDEX events_time ON events (time);
