-- SPDX-License-Identifier: AGPL-3.0-only
CREATE OR REPLACE FUNCTION drive.current_uid() RETURNS text
LANGUAGE sql STABLE AS $$
 SELECT CASE
  WHEN current_setting('drive.visitor', true) LIKE 'user:%'
   AND length(current_setting('drive.visitor', true)) > 5
  THEN substr(current_setting('drive.visitor', true), 6)
  ELSE NULL
 END
$$;

CREATE OR REPLACE FUNCTION drive.owns_file(target text) RETURNS boolean
LANGUAGE sql STABLE SECURITY DEFINER SET search_path = drive, pg_catalog, pg_temp AS $$
 SELECT EXISTS(SELECT 1 FROM drive.files WHERE id = target AND owner = drive.current_uid())
$$;

CREATE OR REPLACE FUNCTION drive.can_read_file(target text) RETURNS boolean
LANGUAGE plpgsql STABLE SECURITY DEFINER SET search_path = drive, pg_catalog, pg_temp AS $$
DECLARE
 actor text := drive.current_uid();
 cur text := target;
 seen text[] := ARRAY[]::text[];
 rec record;
 self_deleted boolean := false;
 self_deleted_by text := '';
 has_read boolean := false;
 has_write boolean := false;
 perm text;
 depth int := 0;
BEGIN
 IF actor IS NULL OR target IS NULL OR target = '' THEN
  RETURN false;
 END IF;
 LOOP
  IF depth >= 64 OR cur = ANY(seen) THEN
   RETURN false;
  END IF;
  seen := seen || cur;
  SELECT id, owner, parent, deleted, deleted_by INTO rec FROM drive.files WHERE id = cur;
  IF NOT FOUND THEN
   RETURN false;
  END IF;
  IF depth = 0 THEN
   IF rec.owner = actor THEN
    RETURN true;
   END IF;
   IF NOT EXISTS(SELECT 1 FROM drive.users WHERE id = rec.owner AND status = 'active') THEN
    RETURN false;
   END IF;
   self_deleted := rec.deleted IS NOT NULL;
   self_deleted_by := coalesce(rec.deleted_by, '');
  ELSIF rec.deleted IS NOT NULL THEN
   RETURN false;
  END IF;
  SELECT permission INTO perm FROM drive.shares WHERE file = cur AND uid = actor;
  IF FOUND THEN
   has_read := true;
   IF perm = 'write' THEN
    has_write := true;
   END IF;
  END IF;
  EXIT WHEN rec.parent IS NULL;
  cur := rec.parent;
  depth := depth + 1;
 END LOOP;
 IF self_deleted THEN
  RETURN self_deleted_by = actor AND has_write;
 END IF;
 RETURN has_read;
END $$;

CREATE OR REPLACE VIEW drive.tree WITH (security_invoker = true) AS WITH RECURSIVE paths AS (
 SELECT f.id, ARRAY[f.id] ids, f.deleted IS NOT NULL trashed FROM drive.files f
 WHERE f.parent IS NULL OR NOT EXISTS (SELECT 1 FROM drive.files p WHERE p.id = f.parent)
 UNION ALL
 SELECT f.id, p.ids || f.id, p.trashed OR f.deleted IS NOT NULL
 FROM drive.files f JOIN paths p ON f.parent = p.id
 WHERE NOT (f.id = ANY(p.ids)) AND cardinality(p.ids) < 64
) SELECT f.*, p.ids, p.trashed, v.id version_id, b.size, b.hash, b.pool, b.id blob FROM paths p JOIN drive.files f USING(id)
LEFT JOIN LATERAL (SELECT id, blob FROM drive.versions WHERE file = f.id ORDER BY seq DESC LIMIT 1) v ON true
LEFT JOIN drive.blobs b ON b.id = v.blob;

ALTER TABLE drive.files ENABLE ROW LEVEL SECURITY;
DROP POLICY IF EXISTS files_select ON drive.files;
CREATE POLICY files_select ON drive.files FOR SELECT USING (drive.can_read_file(id));

ALTER TABLE drive.versions ENABLE ROW LEVEL SECURITY;
DROP POLICY IF EXISTS versions_select ON drive.versions;
CREATE POLICY versions_select ON drive.versions FOR SELECT USING (drive.can_read_file(file));

ALTER TABLE drive.shares ENABLE ROW LEVEL SECURITY;
DROP POLICY IF EXISTS shares_select ON drive.shares;
CREATE POLICY shares_select ON drive.shares FOR SELECT USING (uid = drive.current_uid() OR drive.owns_file(file));

ALTER TABLE drive.links ENABLE ROW LEVEL SECURITY;
DROP POLICY IF EXISTS links_select ON drive.links;
CREATE POLICY links_select ON drive.links FOR SELECT USING (drive.owns_file(file));

REVOKE ALL ON FUNCTION drive.current_uid() FROM PUBLIC;
REVOKE ALL ON FUNCTION drive.owns_file(text) FROM PUBLIC;
REVOKE ALL ON FUNCTION drive.can_read_file(text) FROM PUBLIC;

DO $$
BEGIN
 IF NOT EXISTS (SELECT 1 FROM pg_roles WHERE rolname = 'drive_browse') THEN
  IF EXISTS (SELECT 1 FROM pg_roles WHERE rolname = current_user AND (rolsuper OR rolcreaterole)) THEN
   CREATE ROLE drive_browse NOLOGIN NOSUPERUSER NOCREATEDB NOCREATEROLE NOBYPASSRLS;
  END IF;
 END IF;
 IF EXISTS (SELECT 1 FROM pg_roles WHERE rolname = 'drive_browse') THEN
  GRANT USAGE ON SCHEMA drive TO drive_browse;
  GRANT EXECUTE ON FUNCTION drive.current_uid(), drive.owns_file(text), drive.can_read_file(text) TO drive_browse;
  GRANT SELECT ON drive.files, drive.versions, drive.blobs, drive.shares, drive.favorites, drive.recent, drive.tree TO drive_browse;
  GRANT SELECT (id, status) ON drive.users TO drive_browse;
 END IF;
END $$;
