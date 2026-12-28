-- SPDX-License-Identifier: AGPL-3.0-only
ALTER TABLE pages ADD COLUMN IF NOT EXISTS published boolean NOT NULL DEFAULT true;
ALTER TABLE pages ADD COLUMN IF NOT EXISTS titles jsonb NOT NULL DEFAULT '{}'::jsonb;
ALTER TABLE pages ADD COLUMN IF NOT EXISTS bodies jsonb NOT NULL DEFAULT '{}'::jsonb;
ALTER TABLE pages ADD COLUMN IF NOT EXISTS draft jsonb;
ALTER TABLE pages ADD COLUMN IF NOT EXISTS draft_updated timestamptz;
