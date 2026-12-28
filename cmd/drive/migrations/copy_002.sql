-- SPDX-License-Identifier: AGPL-3.0-only
ALTER TABLE drive.copy_items ADD COLUMN IF NOT EXISTS dest_pool text NOT NULL DEFAULT '';
CREATE INDEX IF NOT EXISTS copy_items_dest_pool_running ON drive.copy_items(dest_pool) WHERE dest_pool <> '' AND status = 'running' AND NOT settled;
