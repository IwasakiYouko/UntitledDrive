-- SPDX-License-Identifier: AGPL-3.0-only
ALTER TABLE pools ADD COLUMN profile text UNIQUE;
ALTER TABLE pools ADD COLUMN endpoint_id text UNIQUE;
CREATE TABLE transfers(
 pool text REFERENCES pools, object text NOT NULL, remote_name text NOT NULL,
 status text NOT NULL DEFAULT 'queued', attempts integer NOT NULL DEFAULT 0,
 retry_at timestamptz NOT NULL DEFAULT now(), updated timestamptz NOT NULL DEFAULT now(),
 PRIMARY KEY(pool,object)
);
CREATE INDEX transfer_due ON transfers(status,retry_at);
CREATE FUNCTION enqueue_remote() RETURNS trigger LANGUAGE plpgsql AS $$
DECLARE object_id text;
BEGIN
 IF TG_TABLE_NAME='replicas' THEN object_id:=NEW.blob; ELSE object_id:=NEW.id; END IF;
 IF EXISTS(SELECT FROM pools WHERE id=NEW.pool AND profile IS NOT NULL) THEN
 INSERT INTO transfers(pool,object,remote_name) VALUES(NEW.pool,object_id,replace(gen_random_uuid()::text,'-','')) ON CONFLICT DO NOTHING;
 END IF;
 RETURN NEW;
END $$;
CREATE TRIGGER store_remote AFTER INSERT OR UPDATE OF pool ON blobs FOR EACH ROW EXECUTE FUNCTION enqueue_remote();
CREATE TRIGGER replicate_remote AFTER INSERT ON replicas FOR EACH ROW EXECUTE FUNCTION enqueue_remote();
CREATE TABLE protocol_rules(uid text REFERENCES users ON DELETE CASCADE, protocol text, direction text,
 decision text NOT NULL CHECK(decision IN ('allow','deny')), PRIMARY KEY(uid,protocol,direction));
CREATE TABLE login_attempts(subject text PRIMARY KEY, failures int NOT NULL, until_at timestamptz NOT NULL, next_at timestamptz NOT NULL);
CREATE TABLE traffic(link text REFERENCES links ON DELETE CASCADE,month date,bytes bigint NOT NULL DEFAULT 0,PRIMARY KEY(link,month));
CREATE TABLE link_ranges(link text REFERENCES links ON DELETE CASCADE,visitor text,file text,expires timestamptz,PRIMARY KEY(link,visitor,file));
CREATE TABLE snapshots(id text PRIMARY KEY,status text NOT NULL,created timestamptz DEFAULT now(),size bigint DEFAULT 0,verified timestamptz,error text);
UPDATE settings SET vals='{"transcode":false,"office":true,"cacheBytes":2147483648,"height":1080}'::jsonb||vals WHERE section='media';
UPDATE settings SET vals='{"intervalHours":24,"retainDays":14}'::jsonb||vals WHERE section='backup';
UPDATE settings SET vals='{"monthlyBytes":0,"bytesPerSecond":0,"blockHotlink":false}'::jsonb||vals WHERE section='links';
UPDATE settings SET vals='{"loginChallenge":3,"loginLock":10,"lockMinutes":15}'::jsonb||vals WHERE section='auth';
CREATE TABLE remote_health(endpoint text PRIMARY KEY, halted boolean DEFAULT false, reason text NOT NULL DEFAULT '', updated timestamptz NOT NULL DEFAULT now());
CREATE TABLE remote_denials(endpoint text NOT NULL, created timestamptz NOT NULL DEFAULT now());
CREATE INDEX remote_recent ON remote_denials(endpoint,created);
ALTER TABLE garbage ADD COLUMN eligible timestamptz NOT NULL DEFAULT now();
CREATE FUNCTION protect_garbage() RETURNS trigger LANGUAGE plpgsql AS $$
BEGIN
 IF EXISTS(SELECT FROM settings WHERE section='backup' AND (vals->>'enabled')::boolean) THEN
 NEW.eligible:=now()+make_interval(days=>(SELECT (vals->>'retainDays')::int FROM settings WHERE section='backup'));
 END IF;
 RETURN NEW;
END $$;
CREATE TRIGGER defer_purge BEFORE INSERT ON garbage FOR EACH ROW EXECUTE FUNCTION protect_garbage();
CREATE TABLE identity_events(event text PRIMARY KEY, created timestamptz NOT NULL DEFAULT now());
