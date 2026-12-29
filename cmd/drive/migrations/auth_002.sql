-- SPDX-License-Identifier: AGPL-3.0-only
ALTER TABLE drive.users ADD COLUMN IF NOT EXISTS delete_after timestamptz;
ALTER TABLE drive.users ADD COLUMN IF NOT EXISTS status_changed_at timestamptz;
