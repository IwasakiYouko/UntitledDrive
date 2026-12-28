-- SPDX-License-Identifier: AGPL-3.0-only
ALTER TABLE drive.shares
 ADD COLUMN IF NOT EXISTS note text NOT NULL DEFAULT '';
