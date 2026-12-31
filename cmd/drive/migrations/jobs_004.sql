-- SPDX-License-Identifier: AGPL-3.0-only
-- Preserve the failed object's verification result across worker transactions.
-- Historical failures have no such evidence.
ALTER TABLE drive.transfers ADD COLUMN readback_mismatch boolean NOT NULL DEFAULT false;
