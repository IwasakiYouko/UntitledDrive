-- SPDX-License-Identifier: AGPL-3.0-only
-- NULL preserves the live whole-pool scan for pre-existing jobs.
ALTER TABLE drive.jobs ADD COLUMN "migrationScope" jsonb
 CHECK ("migrationScope" IS NULL OR (kind='migrate' AND tracked AND jsonb_typeof("migrationScope")='object'));

-- Never cascade from a live blob, owner or group. A lost binding must be
-- detected by the worker, not silently counted as a completed transfer.
CREATE TABLE drive.migration_pending (
 job text NOT NULL REFERENCES drive.jobs(id) ON DELETE CASCADE,
 object text NOT NULL,
 owner text NOT NULL,
 size bigint NOT NULL CHECK(size>=0),
 hash text NOT NULL,
 skip_reason text CHECK (skip_reason IN ('unreferenced','date_changed')),
 PRIMARY KEY(job,object)
);
CREATE INDEX migration_pending_runnable ON drive.migration_pending(job,object)
 WHERE skip_reason IS NULL;
