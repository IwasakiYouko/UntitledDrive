-- SPDX-License-Identifier: AGPL-3.0-only
CREATE TABLE IF NOT EXISTS folder_stats (
 folder text PRIMARY KEY REFERENCES files(id) ON DELETE CASCADE,
 owner text NOT NULL REFERENCES users(id) ON DELETE CASCADE,
 bytes bigint NOT NULL DEFAULT 0 CHECK(bytes>=0),
 file_count bigint NOT NULL DEFAULT 0 CHECK(file_count>=0),
 trashed boolean NOT NULL DEFAULT false
);
CREATE INDEX IF NOT EXISTS folder_stats_top ON folder_stats(owner, bytes DESC, folder) WHERE NOT trashed;

CREATE OR REPLACE FUNCTION folder_stats_add(start_folder text, delta_bytes bigint, delta_files bigint) RETURNS void LANGUAGE plpgsql AS $$
DECLARE
 cur text := start_folder;
 next_p text;
 depth int := 0;
BEGIN
 IF start_folder IS NULL OR (delta_bytes = 0 AND delta_files = 0) THEN
  RETURN;
 END IF;
 WHILE cur IS NOT NULL AND depth < 256 LOOP
  UPDATE folder_stats
     SET bytes = GREATEST(0, bytes + delta_bytes),
         file_count = GREATEST(0, file_count + delta_files)
   WHERE folder = cur;
  SELECT parent INTO next_p FROM files WHERE id = cur;
  IF NOT FOUND THEN
   EXIT;
  END IF;
  cur := next_p;
  depth := depth + 1;
 END LOOP;
END $$;

CREATE OR REPLACE FUNCTION folder_current_file_size(fid text) RETURNS bigint LANGUAGE sql STABLE AS $$
 SELECT COALESCE((
  SELECT b.size
  FROM versions v
  JOIN blobs b ON b.id = v.blob
  WHERE v.file = fid
  ORDER BY v.seq DESC
  LIMIT 1
 ), 0)::bigint;
$$;

CREATE OR REPLACE FUNCTION folder_stats_on_files_ins() RETURNS trigger LANGUAGE plpgsql AS $$
DECLARE
 p_trashed boolean := false;
 is_trashed boolean;
BEGIN
 IF NEW.parent IS NOT NULL THEN
  SELECT COALESCE(trashed, false) INTO p_trashed FROM folder_stats WHERE folder = NEW.parent;
  IF NOT FOUND THEN
   p_trashed := false;
  END IF;
 END IF;
 is_trashed := (NEW.deleted IS NOT NULL) OR p_trashed;
 IF NEW.kind = 'folder' THEN
  INSERT INTO folder_stats(folder, owner, bytes, file_count, trashed)
  VALUES (NEW.id, NEW.owner, 0, 0, is_trashed)
  ON CONFLICT (folder) DO NOTHING;
 ELSIF NOT is_trashed AND NEW.parent IS NOT NULL THEN
  PERFORM folder_stats_add(NEW.parent, 0, 1);
 END IF;
 RETURN NULL;
END $$;

CREATE OR REPLACE FUNCTION folder_stats_on_files_upd() RETURNS trigger LANGUAGE plpgsql AS $$
DECLARE
 was_trashed boolean := false;
 now_trashed boolean := false;
 p_trashed boolean := false;
 sub_bytes bigint := 0;
 sub_files bigint := 0;
BEGIN
 IF OLD.parent IS NOT DISTINCT FROM NEW.parent AND (OLD.deleted IS NULL) IS NOT DISTINCT FROM (NEW.deleted IS NULL) THEN
  RETURN NULL;
 END IF;
 IF OLD.kind = 'folder' THEN
  SELECT trashed, bytes, file_count INTO was_trashed, sub_bytes, sub_files
  FROM folder_stats WHERE folder = OLD.id;
  IF NOT FOUND THEN
   was_trashed := (OLD.deleted IS NOT NULL);
   sub_bytes := 0;
   sub_files := 0;
  END IF;
 ELSE
  IF OLD.parent IS NOT NULL THEN
   SELECT COALESCE(trashed, false) INTO p_trashed FROM folder_stats WHERE folder = OLD.parent;
   IF NOT FOUND THEN p_trashed := false; END IF;
  END IF;
  was_trashed := (OLD.deleted IS NOT NULL) OR p_trashed;
  sub_bytes := folder_current_file_size(NEW.id);
  sub_files := 1;
 END IF;

 p_trashed := false;
 IF NEW.parent IS NOT NULL THEN
  SELECT COALESCE(trashed, false) INTO p_trashed FROM folder_stats WHERE folder = NEW.parent;
  IF NOT FOUND THEN p_trashed := false; END IF;
 END IF;
 now_trashed := (NEW.deleted IS NOT NULL) OR p_trashed;

 IF NOT was_trashed AND OLD.parent IS NOT NULL AND (now_trashed OR OLD.parent IS DISTINCT FROM NEW.parent) THEN
  PERFORM folder_stats_add(OLD.parent, -sub_bytes, -sub_files);
 END IF;

 IF NEW.kind = 'folder' AND was_trashed IS DISTINCT FROM now_trashed THEN
  IF now_trashed THEN
   WITH RECURSIVE sub AS (
    SELECT NEW.id AS id
    UNION ALL
    SELECT f.id FROM files f JOIN sub s ON f.parent = s.id WHERE f.kind = 'folder'
   )
   UPDATE folder_stats SET trashed = true WHERE folder IN (SELECT id FROM sub);
  ELSE
   WITH RECURSIVE sub AS (
    SELECT NEW.id AS id
    UNION ALL
    SELECT f.id FROM files f JOIN sub s ON f.parent = s.id WHERE f.kind = 'folder' AND f.deleted IS NULL
   )
   UPDATE folder_stats SET trashed = false WHERE folder IN (SELECT id FROM sub);
  END IF;
 END IF;

 IF NOT now_trashed AND NEW.parent IS NOT NULL AND (was_trashed OR OLD.parent IS DISTINCT FROM NEW.parent) THEN
  PERFORM folder_stats_add(NEW.parent, sub_bytes, sub_files);
 END IF;
 RETURN NULL;
END $$;

CREATE OR REPLACE FUNCTION folder_stats_on_files_del() RETURNS trigger LANGUAGE plpgsql AS $$
DECLARE
 was_trashed boolean := false;
 p_trashed boolean := false;
 sub_bytes bigint := 0;
 sub_files bigint := 0;
BEGIN
 IF OLD.kind = 'folder' THEN
  SELECT trashed, bytes, file_count INTO was_trashed, sub_bytes, sub_files
  FROM folder_stats WHERE folder = OLD.id;
  IF FOUND AND NOT was_trashed THEN
   IF OLD.parent IS NOT NULL THEN
    PERFORM folder_stats_add(OLD.parent, -sub_bytes, -sub_files);
   END IF;
   WITH RECURSIVE sub AS (
    SELECT OLD.id AS id
    UNION ALL
    SELECT f.id FROM files f JOIN sub s ON f.parent = s.id WHERE f.kind = 'folder'
   )
   UPDATE folder_stats SET trashed = true WHERE folder IN (SELECT id FROM sub);
  END IF;
 ELSIF OLD.deleted IS NULL AND OLD.parent IS NOT NULL THEN
  SELECT trashed INTO p_trashed FROM folder_stats WHERE folder = OLD.parent;
  IF FOUND AND NOT p_trashed THEN
   PERFORM folder_stats_add(OLD.parent, -folder_current_file_size(OLD.id), -1);
  END IF;
 END IF;
 RETURN OLD;
END $$;

CREATE OR REPLACE FUNCTION folder_stats_on_versions_ins() RETURNS trigger LANGUAGE plpgsql AS $$
DECLARE
 f_parent text;
 f_deleted timestamptz;
 p_trashed boolean;
 new_sz bigint := 0;
 prev_sz bigint := 0;
BEGIN
 SELECT parent, deleted INTO f_parent, f_deleted FROM files WHERE id = NEW.file;
 IF NOT FOUND OR f_parent IS NULL OR f_deleted IS NOT NULL THEN
  RETURN NULL;
 END IF;
 SELECT trashed INTO p_trashed FROM folder_stats WHERE folder = f_parent;
 IF NOT FOUND OR p_trashed THEN
  RETURN NULL;
 END IF;
 IF EXISTS (SELECT 1 FROM versions WHERE file = NEW.file AND seq > NEW.seq) THEN
  RETURN NULL;
 END IF;
 SELECT COALESCE(size, 0) INTO new_sz FROM blobs WHERE id = NEW.blob;
 SELECT COALESCE((
  SELECT b.size
  FROM versions v
  JOIN blobs b ON b.id = v.blob
  WHERE v.file = NEW.file AND v.id <> NEW.id
  ORDER BY v.seq DESC
  LIMIT 1
 ), 0) INTO prev_sz;
 IF new_sz <> prev_sz THEN
  PERFORM folder_stats_add(f_parent, new_sz - prev_sz, 0);
 END IF;
 RETURN NULL;
END $$;

CREATE OR REPLACE FUNCTION folder_stats_on_versions_del() RETURNS trigger LANGUAGE plpgsql AS $$
DECLARE
 f_parent text;
 f_deleted timestamptz;
 p_trashed boolean;
 old_sz bigint := 0;
 next_sz bigint := 0;
BEGIN
 SELECT parent, deleted INTO f_parent, f_deleted FROM files WHERE id = OLD.file;
 IF NOT FOUND OR f_parent IS NULL OR f_deleted IS NOT NULL THEN
  RETURN NULL;
 END IF;
 SELECT trashed INTO p_trashed FROM folder_stats WHERE folder = f_parent;
 IF NOT FOUND OR p_trashed THEN
  RETURN NULL;
 END IF;
 IF EXISTS (SELECT 1 FROM versions WHERE file = OLD.file AND seq > OLD.seq) THEN
  RETURN NULL;
 END IF;
 SELECT COALESCE(size, 0) INTO old_sz FROM blobs WHERE id = OLD.blob;
 SELECT COALESCE((
  SELECT b.size
  FROM versions v
  JOIN blobs b ON b.id = v.blob
  WHERE v.file = OLD.file
  ORDER BY v.seq DESC
  LIMIT 1
 ), 0) INTO next_sz;
 IF next_sz <> old_sz THEN
  PERFORM folder_stats_add(f_parent, next_sz - old_sz, 0);
 END IF;
 RETURN NULL;
END $$;

CREATE OR REPLACE FUNCTION rebuild_folder_stats() RETURNS void LANGUAGE plpgsql AS $$
BEGIN
 TRUNCATE folder_stats;
 INSERT INTO folder_stats(folder, owner, bytes, file_count, trashed)
 WITH RECURSIVE tree_state AS (
  SELECT id, owner, parent, kind, deleted, (deleted IS NOT NULL) AS trashed
  FROM files WHERE parent IS NULL
  UNION ALL
  SELECT f.id, f.owner, f.parent, f.kind, f.deleted, (ts.trashed OR f.deleted IS NOT NULL) AS trashed
  FROM files f JOIN tree_state ts ON f.parent = ts.id
 ),
 file_sizes AS (
  SELECT f.id, f.parent,
         COALESCE((
          SELECT b.size
          FROM versions v
          JOIN blobs b ON b.id = v.blob
          WHERE v.file = f.id
          ORDER BY v.seq DESC
          LIMIT 1
         ), 0)::bigint AS sz
  FROM files f
  WHERE f.kind = 'file' AND f.deleted IS NULL AND f.parent IS NOT NULL
 ),
 contrib AS (
  SELECT fs.parent AS folder, fs.sz AS sz, 1::bigint AS cnt, p.deleted AS p_deleted, p.parent AS next_parent
  FROM file_sizes fs JOIN files p ON p.id = fs.parent
  UNION ALL
  SELECT c.next_parent AS folder, c.sz, c.cnt, p.deleted AS p_deleted, p.parent AS next_parent
  FROM contrib c JOIN files p ON p.id = c.next_parent
  WHERE c.p_deleted IS NULL AND c.next_parent IS NOT NULL
 ),
 agg AS (
  SELECT folder, COALESCE(SUM(sz), 0)::bigint AS bytes, COALESCE(SUM(cnt), 0)::bigint AS file_count
  FROM contrib
  GROUP BY folder
 )
 SELECT ts.id, ts.owner, COALESCE(a.bytes, 0), COALESCE(a.file_count, 0), ts.trashed
 FROM tree_state ts
 LEFT JOIN agg a ON a.folder = ts.id
 WHERE ts.kind = 'folder';
END $$;

DROP TRIGGER IF EXISTS trg_folder_stats_files_ins ON files;
CREATE TRIGGER trg_folder_stats_files_ins AFTER INSERT ON files FOR EACH ROW EXECUTE FUNCTION folder_stats_on_files_ins();
DROP TRIGGER IF EXISTS trg_folder_stats_files_upd ON files;
CREATE TRIGGER trg_folder_stats_files_upd AFTER UPDATE OF parent, deleted ON files FOR EACH ROW EXECUTE FUNCTION folder_stats_on_files_upd();
DROP TRIGGER IF EXISTS trg_folder_stats_files_del ON files;
CREATE TRIGGER trg_folder_stats_files_del BEFORE DELETE ON files FOR EACH ROW EXECUTE FUNCTION folder_stats_on_files_del();
DROP TRIGGER IF EXISTS trg_folder_stats_versions_ins ON versions;
CREATE TRIGGER trg_folder_stats_versions_ins AFTER INSERT ON versions FOR EACH ROW EXECUTE FUNCTION folder_stats_on_versions_ins();
DROP TRIGGER IF EXISTS trg_folder_stats_versions_del ON versions;
CREATE TRIGGER trg_folder_stats_versions_del AFTER DELETE ON versions FOR EACH ROW EXECUTE FUNCTION folder_stats_on_versions_del();

SELECT rebuild_folder_stats();
