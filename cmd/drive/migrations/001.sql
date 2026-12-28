-- SPDX-License-Identifier: AGPL-3.0-only
CREATE TABLE pools (
 id text PRIMARY KEY, name text UNIQUE NOT NULL, driver text NOT NULL DEFAULT 'local',
 status text NOT NULL DEFAULT 'active', budget bigint NOT NULL CHECK(budget>=0),
 weight integer NOT NULL CHECK(weight BETWEEN 1 AND 1000), marker text NOT NULL,
 created timestamptz NOT NULL DEFAULT now()
);
CREATE TABLE users (
 id text PRIMARY KEY, username text NOT NULL, display_name text NOT NULL, email text NOT NULL DEFAULT '',
 verified boolean NOT NULL DEFAULT false, password text NOT NULL, role text NOT NULL CHECK(role IN ('user','admin','superadmin')),
 status text NOT NULL DEFAULT 'active', quota bigint NOT NULL CHECK(quota>=0), pool text REFERENCES pools,
 preferences jsonb NOT NULL DEFAULT '{}', totp text NOT NULL DEFAULT '', last_step bigint NOT NULL DEFAULT -1,
 recovery jsonb NOT NULL DEFAULT '[]', created timestamptz NOT NULL DEFAULT now()
);
CREATE UNIQUE INDEX username_unique ON users(lower(username));
CREATE UNIQUE INDEX email_unique ON users(lower(email)) WHERE verified;
CREATE TABLE sessions (
 id text PRIMARY KEY, digest text UNIQUE NOT NULL, uid text REFERENCES users ON DELETE CASCADE,
 method text NOT NULL, agent text NOT NULL, created timestamptz NOT NULL DEFAULT now(),
 seen timestamptz NOT NULL DEFAULT now(), renewed timestamptz NOT NULL DEFAULT now(), expires timestamptz NOT NULL
);
CREATE TABLE challenges (
 digest text PRIMARY KEY, purpose text NOT NULL, subject text NOT NULL, payload text NOT NULL DEFAULT '',
 expires timestamptz NOT NULL, created timestamptz NOT NULL DEFAULT now()
);
CREATE TABLE settings(section text PRIMARY KEY, version int NOT NULL DEFAULT 1, vals jsonb NOT NULL);
INSERT INTO settings(section, vals) VALUES
 ('site','{"siteName":"阳子云空间","locale":"zh-CN","theme":"system"}'),
 ('auth','{"registration":false,"approval":true,"emailLogin":false,"adminIdle":30,"defaultQuota":10737418240}'),
 ('storage','{"maxVersions":10,"trashDays":30}'),('links','{"defaultDays":7,"maxDays":90,"allowPermanent":false}'),
 ('performance','{"workers":1}'),('media','{"transcode":false}'),('backup','{"enabled":false}'),
 ('providers','{"providers":[]}'),('smtp','{"enabled":false}'),('access','{}'),('captcha','{"mode":"local"}');
CREATE TABLE history(id bigserial PRIMARY KEY, actor text NOT NULL, section text NOT NULL, version int NOT NULL, vals jsonb NOT NULL, created timestamptz DEFAULT now());
CREATE TABLE pages(slug text PRIMARY KEY,title text NOT NULL, body text NOT NULL,version int DEFAULT 1,updated timestamptz DEFAULT now());
CREATE TABLE audit(id bigserial PRIMARY KEY,actor text NOT NULL,action text NOT NULL,target text NOT NULL,created timestamptz DEFAULT now());
CREATE TABLE notifications(id bigserial PRIMARY KEY,uid text REFERENCES users ON DELETE CASCADE,message text NOT NULL,seen boolean DEFAULT false,created timestamptz DEFAULT now());
CREATE TABLE files (
 id text PRIMARY KEY, owner text NOT NULL REFERENCES users ON DELETE CASCADE, parent text REFERENCES files ON DELETE CASCADE,
 name text NOT NULL, kind text NOT NULL CHECK(kind IN ('file','folder')), author text NOT NULL, created timestamptz NOT NULL DEFAULT now(),
 updated timestamptz NOT NULL DEFAULT now(), deleted timestamptz, deleted_by text
);
CREATE UNIQUE INDEX live_name ON files(owner,coalesce(parent,''),lower(name)) WHERE deleted IS NULL;
CREATE INDEX children ON files(parent);
CREATE TABLE blobs(id text PRIMARY KEY, pool text NOT NULL REFERENCES pools,size bigint NOT NULL CHECK(size>=0),hash text NOT NULL);
CREATE TABLE replicas(blob text REFERENCES blobs ON DELETE CASCADE,pool text REFERENCES pools, keep_until timestamptz, PRIMARY KEY(blob,pool));
CREATE TABLE versions (
 id text PRIMARY KEY, seq bigserial UNIQUE, file text NOT NULL REFERENCES files ON DELETE CASCADE, blob text NOT NULL REFERENCES blobs,
 author text NOT NULL, created timestamptz NOT NULL DEFAULT now()
);
CREATE INDEX latest ON versions(file,seq DESC);
CREATE INDEX by_blob ON versions(blob);
CREATE TABLE favorites(uid text REFERENCES users ON DELETE CASCADE,file text REFERENCES files ON DELETE CASCADE,PRIMARY KEY(uid,file));
CREATE TABLE shares(id text PRIMARY KEY, file text NOT NULL REFERENCES files ON DELETE CASCADE, uid text NOT NULL REFERENCES users ON DELETE CASCADE,
 permission text NOT NULL CHECK(permission IN ('read','write')),created timestamptz DEFAULT now(), UNIQUE(file,uid));
CREATE TABLE links(id text PRIMARY KEY,file text NOT NULL REFERENCES files ON DELETE CASCADE, token text UNIQUE NOT NULL, password text NOT NULL,
 expires timestamptz, downloads bigint DEFAULT 0, cap bigint NOT NULL CHECK(cap>=0), preview boolean, direct boolean,note text,created timestamptz DEFAULT now(),revoked timestamptz);
CREATE TABLE visits(id bigserial PRIMARY KEY,link text REFERENCES links ON DELETE CASCADE,action text NOT NULL,created timestamptz DEFAULT now());
CREATE TABLE changes(id bigserial PRIMARY KEY,owner text NOT NULL, file text NOT NULL,actor text NOT NULL,action text NOT NULL,created timestamptz DEFAULT now());
CREATE TABLE uploads (
 id text PRIMARY KEY, uid text NOT NULL REFERENCES users ON DELETE CASCADE,owner text NOT NULL REFERENCES users ON DELETE CASCADE,
 parent text NOT NULL, name text NOT NULL,pool text NOT NULL REFERENCES pools,size bigint NOT NULL CHECK(size>=0),
 pos bigint NOT NULL DEFAULT 0, conflict text NOT NULL, expires timestamptz NOT NULL
);
CREATE TABLE jobs (id text PRIMARY KEY,kind text NOT NULL,source text NOT NULL,target text NOT NULL,
 status text NOT NULL DEFAULT 'queued',created timestamptz DEFAULT now(),updated timestamptz DEFAULT now(),done bigint DEFAULT 0,error text DEFAULT '');
CREATE VIEW tree AS WITH RECURSIVE paths AS (
 SELECT id,ARRAY[id] ids,deleted IS NOT NULL trashed FROM files WHERE parent IS NULL
 UNION ALL SELECT f.id,p.ids||f.id,p.trashed OR f.deleted IS NOT NULL FROM files f JOIN paths p ON f.parent=p.id
) SELECT f.*,p.ids,p.trashed,v.id version_id,b.size,b.hash,b.pool,b.id blob FROM paths p JOIN files f USING(id)
LEFT JOIN LATERAL (SELECT id,blob FROM versions WHERE file=f.id ORDER BY seq DESC LIMIT 1) v ON true LEFT JOIN blobs b ON b.id=v.blob;
