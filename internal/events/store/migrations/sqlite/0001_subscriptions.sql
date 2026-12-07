-- Event subscriptions: where events are sent, signed with secret. While a
-- rotated secret overlaps, deliveries are signed with previous_secret too.
CREATE TABLE event_subscriptions (
	id                  TEXT    PRIMARY KEY,
	url                 TEXT    NOT NULL,
	description         TEXT    NOT NULL,
	event_types         TEXT    NOT NULL,
	enabled             INTEGER NOT NULL,
	disabled_reason     TEXT    NOT NULL DEFAULT '',
	failing_since       BIGINT,
	secret              TEXT    NOT NULL,
	previous_secret     TEXT    NOT NULL DEFAULT '',
	previous_expires_at BIGINT,
	created_at          BIGINT  NOT NULL,
	updated_at          BIGINT  NOT NULL,
	version             INTEGER NOT NULL
);

-- One event on its way to one subscription. body is exactly what is sent,
-- so a redelivery sends the same bytes. Retries stop RetryWindow after
-- window_from, the first attempt or the latest redelivery.
CREATE TABLE event_deliveries (
	id              TEXT    PRIMARY KEY,
	subscription_id TEXT    NOT NULL REFERENCES event_subscriptions (id) ON DELETE CASCADE,
	event_id        TEXT    NOT NULL,
	event_type      TEXT    NOT NULL,
	body            TEXT    NOT NULL,
	status          TEXT    NOT NULL,
	attempts        INTEGER NOT NULL DEFAULT 0,
	created_at      BIGINT  NOT NULL,
	window_from     BIGINT  NOT NULL,
	next_at         BIGINT,
	UNIQUE (subscription_id, event_id)
);

CREATE INDEX event_deliveries_due ON event_deliveries (next_at) WHERE next_at IS NOT NULL;
CREATE INDEX event_deliveries_subscription ON event_deliveries (subscription_id, created_at);

-- Every attempt: the receiver's status (null when unreachable) and latency.
CREATE TABLE event_attempts (
	delivery_id TEXT    NOT NULL REFERENCES event_deliveries (id) ON DELETE CASCADE,
	n           INTEGER NOT NULL,
	at          BIGINT  NOT NULL,
	status      INTEGER,
	latency_ms  INTEGER NOT NULL,
	error       TEXT    NOT NULL,
	PRIMARY KEY (delivery_id, n)
);
