-- SPDX-License-Identifier: AGPL-3.0-only
ALTER TABLE uploads ADD COLUMN started timestamptz NOT NULL DEFAULT now(),
 ADD COLUMN deadline timestamptz NOT NULL DEFAULT now()+interval '7 days',
 ADD COLUMN sha_state text NOT NULL DEFAULT '', ADD COLUMN expected text NOT NULL DEFAULT '',
 ADD COLUMN match_version text NOT NULL DEFAULT '', ADD COLUMN tus boolean NOT NULL DEFAULT false;
CREATE TABLE upload_receipts (
 id text PRIMARY KEY, uid text NOT NULL REFERENCES users ON DELETE CASCADE,
 size bigint NOT NULL, file text, version text, expires timestamptz NOT NULL DEFAULT now()+interval '7 days'
);
CREATE INDEX receipt_expiry ON upload_receipts(expires);
CREATE FUNCTION upload_closed() RETURNS trigger LANGUAGE plpgsql AS $$
BEGIN
 IF EXISTS(SELECT FROM users WHERE id=OLD.uid) THEN
   INSERT INTO upload_receipts(id,uid,size) VALUES(OLD.id,OLD.uid,OLD.size) ON CONFLICT DO NOTHING;
 END IF;
 RETURN NULL;
END $$;
CREATE TRIGGER closed_upload AFTER DELETE ON uploads FOR EACH ROW EXECUTE FUNCTION upload_closed();
CREATE TABLE packs (
 id text PRIMARY KEY, pool text NOT NULL REFERENCES pools, bytes bigint NOT NULL DEFAULT 0,
 dead bigint NOT NULL DEFAULT 0, sealed boolean NOT NULL DEFAULT false, created timestamptz NOT NULL DEFAULT now()
);
CREATE INDEX open_pack ON packs(pool,created) WHERE NOT sealed;
CREATE TABLE pack_entries (
 pool text NOT NULL, blob text NOT NULL, pack text NOT NULL REFERENCES packs,
 start_pos bigint NOT NULL CHECK(start_pos>=0), length bigint NOT NULL CHECK(length BETWEEN 0 AND 16777216),
 crc bigint NOT NULL, PRIMARY KEY(pool,blob), UNIQUE(pack,start_pos)
);
CREATE FUNCTION retire_entry() RETURNS trigger LANGUAGE plpgsql AS $$
BEGIN
 UPDATE packs SET dead=dead+OLD.length+64 WHERE id=OLD.pack;
 RETURN NULL;
END $$;
CREATE TRIGGER retired_entry AFTER DELETE ON pack_entries FOR EACH ROW EXECUTE FUNCTION retire_entry();
UPDATE settings SET vals='{"uploadDays":7,"packMiB":4}'::jsonb||vals WHERE section='storage';
CREATE TABLE node_enrollments(
 id text PRIMARY KEY, profile text NOT NULL, endpoint text NOT NULL, code_hash text UNIQUE,
 expires timestamptz NOT NULL, node_id text, fingerprint text, pin text, status text NOT NULL DEFAULT 'issued',
 created timestamptz NOT NULL DEFAULT now()
);
CREATE UNIQUE INDEX registered_node ON node_enrollments(node_id) WHERE status IN ('pending','approved');
CREATE UNIQUE INDEX registered_certificate ON node_enrollments(fingerprint) WHERE status IN ('pending','approved');
CREATE UNIQUE INDEX registered_profile ON node_enrollments(profile) WHERE status IN ('pending','approved');
CREATE TABLE packed_staging(pool text NOT NULL,blob text NOT NULL,PRIMARY KEY(pool,blob));
