-- SPDX-License-Identifier: AGPL-3.0-only
-- No backfill. Only a fresh key allocated by this version can be proven
-- undispatched. Consume its ticket durably before any object I/O.
CREATE TABLE transfer_unissued (
 pool text NOT NULL, object text NOT NULL, ticket text NOT NULL UNIQUE,
 remote_name text NOT NULL, driver text NOT NULL, profile text NOT NULL,
 endpoint text NOT NULL, marker text NOT NULL, size bigint NOT NULL, hash text NOT NULL,
 next_pool text NOT NULL DEFAULT '', next_marker text, next_endpoint text,
 PRIMARY KEY(pool,object),
 FOREIGN KEY(pool,object) REFERENCES transfers(pool,object) ON DELETE CASCADE
);

-- No pool FK: a retry of the same administrative request must still return
-- its original receipt after retirement, without touching another generation.
CREATE TABLE transfer_settlements (
 tag text PRIMARY KEY, pool text NOT NULL, object text NOT NULL,
 actor text NOT NULL, settled timestamptz NOT NULL DEFAULT now()
);
