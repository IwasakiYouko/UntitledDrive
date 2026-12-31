-- SPDX-License-Identifier: AGPL-3.0-only
-- Positive evidence of an ordinary upload, not just a blob at a remote pool.
CREATE TABLE upload_routes (
 object text PRIMARY KEY REFERENCES blobs ON DELETE CASCADE,
 version text NOT NULL, stage text NOT NULL, target text NOT NULL
);
CREATE INDEX upload_routes_target ON upload_routes(target) WHERE target<>stage;
INSERT INTO upload_routes(object,version,stage,target)
 SELECT b.id,v.id,b.pool,b.pool FROM upload_receipts u JOIN versions v ON v.id=u.version AND v.file=u.file
 JOIN blobs b ON b.id=v.blob AND b.id=u.id JOIN transfers t ON t.pool=b.pool AND t.object=b.id
 JOIN pools p ON p.id=b.pool
 WHERE p.driver IN ('s3','sftp','node','smb','nfs') AND t.status IN ('failed','queued')
 AND NOT EXISTS(SELECT FROM job_objects j WHERE j.object=b.id)
 AND NOT EXISTS(SELECT FROM replicas r WHERE r.blob=b.id);

-- No cascading blob FK: uncertain old writes must outlive the logical file.
CREATE TABLE transfer_holds (
 pool text NOT NULL REFERENCES pools, object text NOT NULL, remote_name text NOT NULL,
 endpoint text NOT NULL, marker text NOT NULL, size bigint NOT NULL, hash text NOT NULL,
 target text NOT NULL, created timestamptz NOT NULL DEFAULT now(),
 PRIMARY KEY(pool,object)
);
CREATE INDEX transfer_holds_object ON transfer_holds(object);

-- A concurrent purge must not orphan the attempted destination when the
-- blob's cascading route disappears. Serialize with the worker's claim.
CREATE FUNCTION hold_redirect_on_purge() RETURNS trigger LANGUAGE plpgsql AS $$
DECLARE dest text;
BEGIN
 SELECT target INTO dest FROM upload_routes WHERE object=OLD.id AND target<>stage;
 IF FOUND THEN
   UPDATE transfers SET status='held',updated=now() WHERE pool=dest AND object=OLD.id;
   INSERT INTO transfer_holds(pool,object,remote_name,endpoint,marker,size,hash,target)
     SELECT dest,OLD.id,t.remote_name,p.endpoint_id,p.marker,OLD.size,OLD.hash,''
     FROM transfers t JOIN pools p ON p.id=t.pool WHERE t.pool=dest AND t.object=OLD.id;
 END IF;
 RETURN OLD;
END $$;
CREATE TRIGGER protect_redirect BEFORE DELETE ON blobs FOR EACH ROW EXECUTE FUNCTION hold_redirect_on_purge();
