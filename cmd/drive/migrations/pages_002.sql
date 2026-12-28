-- SPDX-License-Identifier: AGPL-3.0-only
CREATE TABLE IF NOT EXISTS page_versions (
 id bigserial PRIMARY KEY,
 slug text NOT NULL CHECK(slug IN ('about','privacy','terms','operator')),
 version int NOT NULL CHECK(version>=1),
 state text NOT NULL CHECK(state IN ('scheduled','published','cancelled')),
 title text NOT NULL DEFAULT '',
 body text NOT NULL DEFAULT '',
 titles jsonb NOT NULL DEFAULT '{}'::jsonb,
 bodies jsonb NOT NULL DEFAULT '{}'::jsonb,
 effective_at timestamptz NOT NULL,
 published_by text NOT NULL DEFAULT '',
 notify_all boolean NOT NULL DEFAULT false,
 notified_at timestamptz,
 operator_snapshot jsonb NOT NULL DEFAULT '{}'::jsonb,
 created timestamptz NOT NULL DEFAULT now(),
 activated_at timestamptz
);
CREATE UNIQUE INDEX IF NOT EXISTS page_versions_active_ver ON page_versions(slug, version) WHERE state IN ('published','scheduled');
CREATE UNIQUE INDEX IF NOT EXISTS page_versions_one_scheduled ON page_versions(slug) WHERE state = 'scheduled';
CREATE INDEX IF NOT EXISTS page_versions_due ON page_versions(effective_at) WHERE state = 'scheduled';
CREATE INDEX IF NOT EXISTS page_versions_pub ON page_versions(slug, version DESC) WHERE state = 'published';

CREATE OR REPLACE FUNCTION forbid_published_page_version_mutation() RETURNS trigger LANGUAGE plpgsql AS $$
BEGIN
 IF OLD.state = 'published' THEN
  RAISE EXCEPTION 'published page versions are immutable' USING ERRCODE = '23514';
 END IF;
 RETURN NEW;
END $$;
DROP TRIGGER IF EXISTS trg_page_versions_immutable ON page_versions;
CREATE TRIGGER trg_page_versions_immutable BEFORE UPDATE ON page_versions FOR EACH ROW EXECUTE FUNCTION forbid_published_page_version_mutation();

ALTER TABLE pages ADD COLUMN IF NOT EXISTS effective_at timestamptz;

INSERT INTO page_versions(slug, version, state, title, body, titles, bodies, effective_at, published_by, notify_all, notified_at, operator_snapshot, created, activated_at)
SELECT slug, version, 'published', title, body, titles, bodies, coalesce(effective_at, updated), '', false, null, '{}'::jsonb, updated, updated
FROM pages
WHERE published AND version >= 1 AND slug IN ('privacy','terms')
ON CONFLICT DO NOTHING;

UPDATE pages SET effective_at = updated WHERE published AND effective_at IS NULL;

ALTER TABLE users ADD COLUMN IF NOT EXISTS accepted_terms_version int;
ALTER TABLE users ADD COLUMN IF NOT EXISTS accepted_terms_at timestamptz;
ALTER TABLE users ADD COLUMN IF NOT EXISTS accepted_terms_lang text NOT NULL DEFAULT '';
