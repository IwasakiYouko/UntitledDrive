-- SPDX-License-Identifier: AGPL-3.0-only
CREATE TABLE IF NOT EXISTS repo_sync_state (
 singleton boolean PRIMARY KEY DEFAULT true CHECK(singleton),
 identity_status text NOT NULL DEFAULT 'unverified' CHECK(identity_status IN ('unverified','verified','mismatch')),
 identity_checked_at timestamptz,
 identity_error text NOT NULL DEFAULT '',
 observed_repo jsonb NOT NULL DEFAULT '{}'::jsonb,
 default_branch text NOT NULL DEFAULT '',
 repo_etag text NOT NULL DEFAULT '',
 about_etag text NOT NULL DEFAULT '',
 releases_etag text NOT NULL DEFAULT '',
 rate_limit_until timestamptz,
 last_verify_at timestamptz,
 last_about_refresh_at timestamptz,
 last_update_check_at timestamptz,
 about_schedule text NOT NULL DEFAULT 'off' CHECK(about_schedule IN ('off','daily')),
 update_schedule text NOT NULL DEFAULT 'off' CHECK(update_schedule IN ('off','daily','weekly')),
 about_status text NOT NULL DEFAULT 'never' CHECK(about_status IN ('never','ready','up_to_date','missing','error','rate_limited','repo_mismatch')),
 about_checked_at timestamptz,
 about_error text NOT NULL DEFAULT '',
 about_commit text NOT NULL DEFAULT '',
 about_pending jsonb NOT NULL DEFAULT '{}'::jsonb,
 about_notified_commit text NOT NULL DEFAULT '',
 about_published_meta jsonb NOT NULL DEFAULT '{}'::jsonb,
 update_status text NOT NULL DEFAULT 'never' CHECK(update_status IN ('never','latest','available','no_release','rate_limited','offline','error','repo_mismatch')),
 update_checked_at timestamptz,
 update_error text NOT NULL DEFAULT '',
 update_latest jsonb NOT NULL DEFAULT '{}'::jsonb,
 highest_seen_tag text NOT NULL DEFAULT '',
 update_notified_tag text NOT NULL DEFAULT '',
 updated timestamptz NOT NULL DEFAULT now()
);

INSERT INTO repo_sync_state(singleton) VALUES(true) ON CONFLICT DO NOTHING;

CREATE TABLE IF NOT EXISTS about_snapshots (
 id bigserial PRIMARY KEY,
 repo_id bigint NOT NULL DEFAULT 1508058249,
 commit_sha text NOT NULL DEFAULT '',
 lang text NOT NULL CHECK(lang IN ('zh','en','ja')),
 source text NOT NULL CHECK(source IN ('repo','custom','builtin')),
 title text NOT NULL DEFAULT '',
 markdown text NOT NULL DEFAULT '',
 status text NOT NULL CHECK(status IN ('published','reverted')),
 published_by text NOT NULL DEFAULT '',
 created timestamptz NOT NULL DEFAULT now()
);

CREATE INDEX IF NOT EXISTS about_snapshots_lang_id ON about_snapshots(lang, id DESC);
