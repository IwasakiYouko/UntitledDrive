-- SPDX-License-Identifier: AGPL-3.0-only
CREATE TABLE IF NOT EXISTS install_state (
 singleton boolean PRIMARY KEY DEFAULT true CHECK(singleton),
 token_digest text NOT NULL DEFAULT '',
 step integer NOT NULL DEFAULT 0 CHECK(step BETWEEN 0 AND 6),
 draft jsonb NOT NULL DEFAULT '{}'::jsonb,
 updated timestamptz NOT NULL DEFAULT now(),
 completed_at timestamptz
);
