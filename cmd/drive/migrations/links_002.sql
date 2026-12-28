-- SPDX-License-Identifier: AGPL-3.0-only
ALTER TABLE links ADD COLUMN IF NOT EXISTS hidden_at timestamptz;
