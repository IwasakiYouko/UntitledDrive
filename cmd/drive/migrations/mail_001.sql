-- SPDX-License-Identifier: AGPL-3.0-only
CREATE TABLE IF NOT EXISTS mail_logs (
 id bigserial PRIMARY KEY,
 recipient_masked text NOT NULL,
 purpose text NOT NULL CHECK (purpose IN ('test','login','reset','verify','security')),
 channel text NOT NULL DEFAULT 'smtp',
 status text NOT NULL CHECK (status IN ('sent','failed')),
 duration_ms integer NOT NULL DEFAULT 0 CHECK (duration_ms >= 0),
 error_code text NOT NULL DEFAULT '',
 actor text NOT NULL DEFAULT '',
 created timestamptz NOT NULL DEFAULT now()
);
CREATE INDEX IF NOT EXISTS mail_logs_created_idx ON mail_logs(created DESC, id DESC);
CREATE INDEX IF NOT EXISTS mail_logs_status_idx ON mail_logs(status, id DESC);
CREATE INDEX IF NOT EXISTS mail_logs_purpose_idx ON mail_logs(purpose, id DESC);
