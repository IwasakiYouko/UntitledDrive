-- SPDX-License-Identifier: AGPL-3.0-only
ALTER TABLE audit ADD COLUMN IF NOT EXISTS role text NOT NULL DEFAULT '';
ALTER TABLE audit ADD COLUMN IF NOT EXISTS ip text NOT NULL DEFAULT '';
ALTER TABLE audit ADD COLUMN IF NOT EXISTS result text NOT NULL DEFAULT '';
ALTER TABLE audit ADD COLUMN IF NOT EXISTS summary jsonb NOT NULL DEFAULT '{}'::jsonb;
CREATE INDEX IF NOT EXISTS audit_created_idx ON audit(created DESC, id DESC);
CREATE INDEX IF NOT EXISTS audit_actor_idx ON audit(actor, id DESC);
CREATE INDEX IF NOT EXISTS audit_action_idx ON audit(action, id DESC);
CREATE INDEX IF NOT EXISTS audit_result_idx ON audit(result, id DESC);

CREATE OR REPLACE FUNCTION forbid_audit_update() RETURNS trigger LANGUAGE plpgsql AS $$
BEGIN
 RAISE EXCEPTION 'audit records are append-only' USING ERRCODE = '23514';
END $$;
DROP TRIGGER IF EXISTS trg_audit_no_update ON audit;
CREATE TRIGGER trg_audit_no_update BEFORE UPDATE ON audit FOR EACH ROW EXECUTE FUNCTION forbid_audit_update();

ALTER TABLE history ADD COLUMN IF NOT EXISTS after_vals jsonb;
ALTER TABLE history ADD COLUMN IF NOT EXISTS ip text NOT NULL DEFAULT '';
CREATE INDEX IF NOT EXISTS history_section_idx ON history(section, id DESC);

INSERT INTO settings(section, vals)
VALUES ('audit', '{"retentionDays":365,"truncateIp":false}'::jsonb)
ON CONFLICT (section) DO NOTHING;
