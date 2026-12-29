-- SPDX-License-Identifier: AGPL-3.0-only
DO $$
DECLARE
  con_name text;
BEGIN
  FOR con_name IN
    SELECT c.conname
    FROM pg_constraint c
    WHERE c.conrelid = 'mail_logs'::regclass
      AND c.contype = 'c'
      AND pg_get_constraintdef(c.oid) ILIKE '%purpose%'
  LOOP
    EXECUTE format('ALTER TABLE mail_logs DROP CONSTRAINT IF EXISTS %I', con_name);
  END LOOP;
  ALTER TABLE mail_logs
    ADD CONSTRAINT mail_logs_purpose_check
    CHECK (purpose IN ('test','login','reset','verify','security','invite'));
END $$;
