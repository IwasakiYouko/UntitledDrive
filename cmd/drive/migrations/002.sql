-- SPDX-License-Identifier: AGPL-3.0-only
CREATE TABLE identities(provider text NOT NULL,subject text NOT NULL,uid text NOT NULL REFERENCES users ON DELETE CASCADE,
 created timestamptz NOT NULL DEFAULT now(), PRIMARY KEY(provider,subject), UNIQUE(uid,provider));
CREATE TABLE garbage(pool text REFERENCES pools,object text,PRIMARY KEY(pool,object));
CREATE FUNCTION collect_upload() RETURNS trigger LANGUAGE plpgsql AS $$
BEGIN
 IF NOT EXISTS(SELECT FROM blobs WHERE id=OLD.id) THEN
    INSERT INTO garbage VALUES(OLD.pool, OLD.id) ON CONFLICT DO NOTHING;
 END IF;
 RETURN NULL;
END $$;
CREATE TRIGGER remove_upload AFTER DELETE ON uploads FOR EACH ROW EXECUTE FUNCTION collect_upload();
CREATE FUNCTION collect_object() RETURNS trigger LANGUAGE plpgsql AS $$
BEGIN
 INSERT INTO garbage VALUES(OLD.pool, OLD.id) ON CONFLICT DO NOTHING;
 RETURN NULL;
END $$;
CREATE TRIGGER remove_object AFTER DELETE ON blobs FOR EACH ROW EXECUTE FUNCTION collect_object();
CREATE TABLE installation(singleton boolean primary key default true check(singleton), key_id text NOT NULL);
CREATE TABLE recent(uid text REFERENCES users ON DELETE CASCADE,file text REFERENCES files ON DELETE CASCADE,seen timestamptz NOT NULL DEFAULT now(), PRIMARY KEY(uid,file));
