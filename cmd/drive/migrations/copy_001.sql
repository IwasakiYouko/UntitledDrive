-- SPDX-License-Identifier: AGPL-3.0-only
CREATE TABLE IF NOT EXISTS drive.copy_jobs (
 job text PRIMARY KEY REFERENCES drive.jobs(id) ON DELETE CASCADE,
 actor text NOT NULL REFERENCES drive.users(id) ON DELETE CASCADE,
 dest_owner text NOT NULL REFERENCES drive.users(id) ON DELETE CASCADE,
 dest_parent text NOT NULL DEFAULT '',
 conflict text NOT NULL DEFAULT 'rename' CHECK(conflict IN ('rename','skip','overwrite','fail')),
 total_items bigint NOT NULL DEFAULT 0 CHECK(total_items>=0),
 total_bytes bigint NOT NULL DEFAULT 0 CHECK(total_bytes>=0),
 created timestamptz NOT NULL DEFAULT now(),
 updated timestamptz NOT NULL DEFAULT now()
);
CREATE INDEX IF NOT EXISTS copy_jobs_dest_owner ON drive.copy_jobs(dest_owner);
CREATE INDEX IF NOT EXISTS copy_jobs_dest_parent ON drive.copy_jobs(dest_owner, dest_parent);
CREATE INDEX IF NOT EXISTS copy_jobs_actor ON drive.copy_jobs(actor);

CREATE TABLE IF NOT EXISTS drive.copy_items (
 id text PRIMARY KEY,
 job text NOT NULL REFERENCES drive.copy_jobs(job) ON DELETE CASCADE,
 seq integer NOT NULL CHECK(seq>=0),
 root_src_id text NOT NULL,
 src_id text NOT NULL,
 src_owner text NOT NULL,
 src_parent text NOT NULL DEFAULT '',
 kind text NOT NULL CHECK(kind IN ('file','folder')),
 src_name text NOT NULL,
 src_version_id text NOT NULL DEFAULT '',
 src_blob text NOT NULL DEFAULT '',
 src_hash text NOT NULL DEFAULT '',
 src_size bigint NOT NULL DEFAULT 0 CHECK(src_size>=0),
 dest_parent text NOT NULL DEFAULT '',
 dest_name text NOT NULL,
 dest_owner text NOT NULL REFERENCES drive.users(id) ON DELETE CASCADE,
 reserved_bytes bigint NOT NULL DEFAULT 0 CHECK(reserved_bytes>=0),
 settled boolean NOT NULL DEFAULT false,
 status text NOT NULL DEFAULT 'queued' CHECK(status IN ('queued','running','done','skipped','failed','cancelled')),
 dest_file text NOT NULL DEFAULT '',
 error text NOT NULL DEFAULT '',
 created timestamptz NOT NULL DEFAULT now(),
 updated timestamptz NOT NULL DEFAULT now(),
 UNIQUE(job, seq)
);
CREATE INDEX IF NOT EXISTS copy_items_job_status ON drive.copy_items(job, status, seq);
CREATE INDEX IF NOT EXISTS copy_items_dest_owner_held ON drive.copy_items(dest_owner) WHERE NOT settled AND reserved_bytes > 0;
