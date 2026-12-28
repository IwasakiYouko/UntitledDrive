-- SPDX-License-Identifier: AGPL-3.0-only
CREATE TABLE IF NOT EXISTS user_groups (
 id text PRIMARY KEY,
 name text NOT NULL,
 created timestamptz NOT NULL DEFAULT now()
);
CREATE UNIQUE INDEX IF NOT EXISTS user_groups_name_unique ON user_groups(lower(name));

CREATE TABLE IF NOT EXISTS user_group_members (
 uid text PRIMARY KEY REFERENCES users(id) ON DELETE CASCADE,
 group_id text NOT NULL REFERENCES user_groups(id) ON DELETE CASCADE,
 created timestamptz NOT NULL DEFAULT now()
);
CREATE INDEX IF NOT EXISTS user_group_members_group_idx ON user_group_members(group_id);

CREATE TABLE IF NOT EXISTS pool_rules (
 scope text NOT NULL CHECK(scope IN ('site','group','user')),
 scope_id text NOT NULL,
 pool_ids jsonb NOT NULL DEFAULT '[]'::jsonb,
 allow_overflow boolean NOT NULL DEFAULT false,
 updated_by text NOT NULL DEFAULT '',
 updated timestamptz NOT NULL DEFAULT now(),
 PRIMARY KEY(scope, scope_id)
);

INSERT INTO pool_rules(scope, scope_id, pool_ids, allow_overflow, updated_by)
SELECT 'user', id, jsonb_build_array(pool), false, 'migration'
FROM users
WHERE pool IS NOT NULL AND pool <> ''
ON CONFLICT (scope, scope_id) DO NOTHING;

CREATE OR REPLACE FUNCTION sync_user_pool_rule() RETURNS trigger LANGUAGE plpgsql AS $$
BEGIN
 IF NEW.pool IS DISTINCT FROM OLD.pool THEN
  IF NEW.pool IS NULL OR NEW.pool = '' THEN
   DELETE FROM pool_rules
   WHERE scope='user' AND scope_id=NEW.id
     AND (jsonb_typeof(pool_ids) <> 'array' OR jsonb_array_length(pool_ids) <= 1);
  ELSE
   INSERT INTO pool_rules(scope, scope_id, pool_ids, allow_overflow, updated_by, updated)
   VALUES('user', NEW.id, jsonb_build_array(NEW.pool), false, '', now())
   ON CONFLICT (scope, scope_id) DO UPDATE
   SET pool_ids = EXCLUDED.pool_ids,
       allow_overflow = CASE WHEN pool_rules.pool_ids = EXCLUDED.pool_ids THEN pool_rules.allow_overflow ELSE false END,
       updated = now();
  END IF;
 END IF;
 RETURN NULL;
END $$;

DROP TRIGGER IF EXISTS trg_sync_user_pool_rule ON users;
CREATE TRIGGER trg_sync_user_pool_rule
 AFTER UPDATE OF pool ON users
 FOR EACH ROW EXECUTE FUNCTION sync_user_pool_rule();

CREATE OR REPLACE FUNCTION cleanup_user_pool_rule() RETURNS trigger LANGUAGE plpgsql AS $$
BEGIN
 DELETE FROM pool_rules WHERE scope='user' AND scope_id=OLD.id;
 RETURN NULL;
END $$;

DROP TRIGGER IF EXISTS trg_cleanup_user_pool_rule ON users;
CREATE TRIGGER trg_cleanup_user_pool_rule
 AFTER DELETE ON users
 FOR EACH ROW EXECUTE FUNCTION cleanup_user_pool_rule();

CREATE OR REPLACE FUNCTION cleanup_group_pool_rule() RETURNS trigger LANGUAGE plpgsql AS $$
BEGIN
 DELETE FROM pool_rules WHERE scope='group' AND scope_id=OLD.id;
 RETURN NULL;
END $$;

DROP TRIGGER IF EXISTS trg_cleanup_group_pool_rule ON user_groups;
CREATE TRIGGER trg_cleanup_group_pool_rule
 AFTER DELETE ON user_groups
 FOR EACH ROW EXECUTE FUNCTION cleanup_group_pool_rule();
