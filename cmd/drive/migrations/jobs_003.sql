-- SPDX-License-Identifier: AGPL-3.0-only
-- No backfill: missing replicas alone cannot prove a timed expiry.
CREATE TABLE drive.migration_expiries (
 pool text NOT NULL, object text NOT NULL, job text NOT NULL,
 remote_name text NOT NULL, collected boolean NOT NULL DEFAULT false,
 PRIMARY KEY(job,object),
 FOREIGN KEY(job,object) REFERENCES drive.migration_pending(job,object) ON DELETE CASCADE
);
CREATE INDEX migration_expiries_target ON drive.migration_expiries(pool,object);
