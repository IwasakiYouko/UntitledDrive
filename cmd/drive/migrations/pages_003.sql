-- SPDX-License-Identifier: AGPL-3.0-only
ALTER TABLE pages ADD COLUMN IF NOT EXISTS builtin_rev text NOT NULL DEFAULT '';
ALTER TABLE pages ADD COLUMN IF NOT EXISTS builtin_bodies jsonb NOT NULL DEFAULT '{}'::jsonb;
ALTER TABLE page_versions ADD COLUMN IF NOT EXISTS builtin_rev text NOT NULL DEFAULT '';
ALTER TABLE page_versions ADD COLUMN IF NOT EXISTS builtin_bodies jsonb NOT NULL DEFAULT '{}'::jsonb;

CREATE TABLE IF NOT EXISTS page_builtin_state (
 slug text PRIMARY KEY CHECK(slug IN ('privacy','terms')),
 current_rev text NOT NULL DEFAULT '',
 current_bodies jsonb NOT NULL DEFAULT '{}'::jsonb,
 previous_rev text NOT NULL DEFAULT '',
 previous_bodies jsonb NOT NULL DEFAULT '{}'::jsonb,
 acked_rev text NOT NULL DEFAULT '',
 acked_at timestamptz,
 acked_by text NOT NULL DEFAULT '',
 notified_rev text NOT NULL DEFAULT '',
 updated timestamptz NOT NULL DEFAULT now()
);
