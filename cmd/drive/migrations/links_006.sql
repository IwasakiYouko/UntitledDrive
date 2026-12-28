-- SPDX-License-Identifier: AGPL-3.0-only
ALTER TABLE links ADD COLUMN IF NOT EXISTS speed_bytes bigint NOT NULL DEFAULT 0 CHECK (speed_bytes >= 0);
CREATE INDEX IF NOT EXISTS traffic_owner_month_idx ON traffic(owner, month) WHERE owner <> '';
UPDATE settings SET vals = '{"monthlyAction":"reject"}'::jsonb || vals WHERE section = 'links';
