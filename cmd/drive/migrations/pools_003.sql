-- SPDX-License-Identifier: AGPL-3.0-only
ALTER TABLE pools ADD COLUMN IF NOT EXISTS weight_mode text;
UPDATE pools SET weight_mode = 'manual' WHERE weight_mode IS NULL;
ALTER TABLE pools ALTER COLUMN weight_mode SET DEFAULT 'auto';
ALTER TABLE pools ALTER COLUMN weight_mode SET NOT NULL;
DO $$
BEGIN
 IF NOT EXISTS (
  SELECT 1 FROM pg_constraint
  WHERE conrelid = 'drive.pools'::regclass AND conname = 'pools_weight_mode_check'
 ) THEN
  ALTER TABLE pools ADD CONSTRAINT pools_weight_mode_check CHECK (weight_mode IN ('auto','manual'));
 END IF;
END $$;
