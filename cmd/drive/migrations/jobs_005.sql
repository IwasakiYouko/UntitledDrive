-- SPDX-License-Identifier: AGPL-3.0-only
-- NULL keeps pre-v36 and unscheduled migrations eligible at every tick.
ALTER TABLE drive.jobs ADD COLUMN "migrationPlan" jsonb
 CHECK ("migrationPlan" IS NULL OR (kind='migrate' AND tracked AND jsonb_typeof("migrationPlan")='object'));

CREATE FUNCTION drive.migration_window_open(plan jsonb, instant timestamptz)
RETURNS boolean LANGUAGE sql STABLE AS $$
 SELECT CASE WHEN w IS NULL THEN true
   WHEN lo < hi THEN local_time >= lo AND local_time < hi
   ELSE local_time >= lo OR local_time < hi END
 FROM (SELECT plan->'window' w) cfg
 CROSS JOIN LATERAL (SELECT (w->>'start')::time lo, (w->>'end')::time hi,
   (instant AT TIME ZONE (w->>'timezone'))::time local_time) bounds
$$;

-- Private, unpublished fragments. Neither a replica nor a completion receipt.
CREATE TABLE drive.migration_parts (
 job text NOT NULL REFERENCES drive.jobs(id),
 object text NOT NULL, pool text NOT NULL REFERENCES drive.pools(id), marker text NOT NULL,
 source text NOT NULL, size bigint NOT NULL, hash text NOT NULL,
 name text NOT NULL UNIQUE, ticket text NOT NULL, quarantine text NOT NULL UNIQUE,
 pos bigint NOT NULL DEFAULT 0 CHECK(pos>=0 AND pos<size),
 PRIMARY KEY(job,object)
);
