-- SPDX-License-Identifier: AGPL-3.0-only
ALTER TABLE drive.users ADD COLUMN IF NOT EXISTS avatar_id text NOT NULL DEFAULT '';
ALTER TABLE drive.users ADD COLUMN IF NOT EXISTS avatar_updated timestamptz;
CREATE TABLE IF NOT EXISTS drive.site_assets (
 kind text PRIMARY KEY,
 asset_id text NOT NULL,
 updated timestamptz NOT NULL DEFAULT now()
);
