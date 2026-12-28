-- SPDX-License-Identifier: AGPL-3.0-only
DO $$
DECLARE
 rec record;
BEGIN
 FOR rec IN
  SELECT n.nspname, cls.relname, c.conname
  FROM pg_constraint c
  JOIN pg_class cls ON cls.oid = c.conrelid
  JOIN pg_namespace n ON n.oid = cls.relnamespace
  WHERE c.contype = 'f'
   AND c.confrelid = 'drive.links'::regclass
   AND c.conrelid IN ('drive.visits'::regclass, 'drive.traffic'::regclass)
 LOOP
  EXECUTE format('ALTER TABLE %I.%I DROP CONSTRAINT %I', rec.nspname, rec.relname, rec.conname);
 END LOOP;
END $$;

ALTER TABLE visits ADD COLUMN IF NOT EXISTS file text NOT NULL DEFAULT '';
ALTER TABLE visits ADD COLUMN IF NOT EXISTS file_name text NOT NULL DEFAULT '';
ALTER TABLE visits ADD COLUMN IF NOT EXISTS owner text NOT NULL DEFAULT '';
ALTER TABLE visits ADD COLUMN IF NOT EXISTS ip text NOT NULL DEFAULT '';
ALTER TABLE visits ADD COLUMN IF NOT EXISTS agent text NOT NULL DEFAULT '';

ALTER TABLE traffic ADD COLUMN IF NOT EXISTS owner text NOT NULL DEFAULT '';

UPDATE visits v
SET file = CASE WHEN v.file = '' THEN f.id ELSE v.file END,
    file_name = CASE WHEN v.file_name = '' THEN f.name ELSE v.file_name END,
    owner = CASE WHEN v.owner = '' THEN f.owner ELSE v.owner END
FROM links l JOIN files f ON f.id = l.file
WHERE v.link = l.id AND (v.file = '' OR v.file_name = '' OR v.owner = '');

UPDATE traffic tr
SET owner = f.owner
FROM links l JOIN files f ON f.id = l.file
WHERE tr.link = l.id AND tr.owner = '';

CREATE INDEX IF NOT EXISTS visits_created_idx ON visits(created);
CREATE INDEX IF NOT EXISTS visits_link_idx ON visits(link, id DESC);
CREATE INDEX IF NOT EXISTS links_expires_idx ON links(expires) WHERE expires IS NOT NULL;

UPDATE settings
SET vals = '{"visitDays":90,"truncateIp":false}'::jsonb || vals
WHERE section = 'links';
