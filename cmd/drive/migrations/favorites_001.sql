-- SPDX-License-Identifier: AGPL-3.0-only
ALTER TABLE favorites ADD COLUMN IF NOT EXISTS created timestamptz DEFAULT now();
UPDATE favorites SET created = now() WHERE created IS NULL;
CREATE INDEX IF NOT EXISTS favorites_uid_created_idx ON favorites (uid, created DESC NULLS LAST, file);
