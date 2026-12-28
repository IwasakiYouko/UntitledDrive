-- SPDX-License-Identifier: AGPL-3.0-only
ALTER TABLE drive.upload_receipts
 ADD COLUMN IF NOT EXISTS conflict_copy boolean NOT NULL DEFAULT false,
 ADD COLUMN IF NOT EXISTS conflict_original_name text NOT NULL DEFAULT '',
 ADD COLUMN IF NOT EXISTS conflict_original_id text NOT NULL DEFAULT '';
