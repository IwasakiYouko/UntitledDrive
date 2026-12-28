-- SPDX-License-Identifier: AGPL-3.0-only
CREATE TABLE IF NOT EXISTS drive.media_metadata (
 version_id text PRIMARY KEY REFERENCES drive.versions(id) ON DELETE CASCADE,
 file_id text NOT NULL REFERENCES drive.files(id) ON DELETE CASCADE,
 blob_id text NOT NULL REFERENCES drive.blobs(id) ON DELETE CASCADE,
 container text NOT NULL DEFAULT '',
 video_codec text NOT NULL DEFAULT '',
 audio_codec text NOT NULL DEFAULT '',
 duration_ms bigint NOT NULL DEFAULT 0 CHECK (duration_ms >= 0),
 width integer NOT NULL DEFAULT 0 CHECK (width >= 0),
 height integer NOT NULL DEFAULT 0 CHECK (height >= 0),
 audio_tracks jsonb NOT NULL DEFAULT '[]'::jsonb,
 subtitle_tracks jsonb NOT NULL DEFAULT '[]'::jsonb,
 probed_at timestamptz NOT NULL DEFAULT now()
);
CREATE INDEX IF NOT EXISTS media_metadata_file_idx ON drive.media_metadata(file_id);
