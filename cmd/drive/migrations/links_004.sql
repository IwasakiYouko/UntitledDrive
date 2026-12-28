-- SPDX-License-Identifier: AGPL-3.0-only
ALTER TABLE links ADD COLUMN IF NOT EXISTS reminded_for timestamptz;
CREATE INDEX IF NOT EXISTS links_remind_idx ON links(expires) WHERE expires IS NOT NULL AND revoked IS NULL AND hidden_at IS NULL;
UPDATE settings
SET vals = '{"remindDays":1}'::jsonb || vals
WHERE section = 'links';
