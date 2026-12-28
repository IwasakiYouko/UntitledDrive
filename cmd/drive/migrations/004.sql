-- SPDX-License-Identifier: AGPL-3.0-only
-- Early installations of version 3 did not create the Apple event replay table.
CREATE TABLE IF NOT EXISTS drive.identity_events (
    event text PRIMARY KEY,
    created timestamptz NOT NULL DEFAULT now()
);
