-- SPDX-License-Identifier: AGPL-3.0-only
ALTER TABLE links ADD COLUMN IF NOT EXISTS token_cipher text NOT NULL DEFAULT '';
