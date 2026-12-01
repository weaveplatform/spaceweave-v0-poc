-- A Google service account's key, for reading people's groups from
-- Google's Cloud Identity API; empty uses the server's own credentials.
-- Like client_secret, it is written by the admin page and never read back.
ALTER TABLE identity_providers ADD COLUMN directory_key TEXT NOT NULL DEFAULT '';
