-- SPDX-License-Identifier: AGPL-3.0-only
ALTER TABLE drive.jobs ADD COLUMN IF NOT EXISTS tracked boolean NOT NULL DEFAULT false;
CREATE TABLE IF NOT EXISTS drive.job_objects (
 job text NOT NULL REFERENCES drive.jobs(id) ON DELETE CASCADE,
 object text NOT NULL,
 created timestamptz NOT NULL DEFAULT now(),
 PRIMARY KEY(job, object)
);
CREATE INDEX IF NOT EXISTS job_objects_object ON drive.job_objects(object);
