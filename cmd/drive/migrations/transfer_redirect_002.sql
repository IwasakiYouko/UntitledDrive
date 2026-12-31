-- SPDX-License-Identifier: AGPL-3.0-only
-- A claim is live only for the exact database session doing the I/O.
CREATE TABLE redirect_claims (
 object text PRIMARY KEY, token text NOT NULL, target text NOT NULL,
 bytes bigint NOT NULL, backend integer NOT NULL, started timestamptz NOT NULL
);
CREATE VIEW live_redirect_claims AS
 SELECT c.* FROM redirect_claims c JOIN pg_stat_activity a
 ON a.pid=c.backend AND a.backend_start=c.started;

-- Kept across deletion of the logical blob and independent of remote holds.
CREATE TABLE redirect_staging (
 object text PRIMARY KEY, pool text NOT NULL REFERENCES pools,
 marker text NOT NULL, endpoint text NOT NULL, identity_key text NOT NULL,
 changed text NOT NULL, quarantine text NOT NULL,
 dest text, dest_marker text, dest_endpoint text, dest_key text
);
