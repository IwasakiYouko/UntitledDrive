-- SPDX-License-Identifier: AGPL-3.0-only
CREATE TABLE IF NOT EXISTS drive.known_devices (
 uid text NOT NULL REFERENCES drive.users(id) ON DELETE CASCADE,
 fingerprint text NOT NULL,
 browser text NOT NULL DEFAULT '',
 os text NOT NULL DEFAULT '',
 created timestamptz NOT NULL DEFAULT now(),
 last_seen timestamptz NOT NULL DEFAULT now(),
 PRIMARY KEY(uid, fingerprint)
);
