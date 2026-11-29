ALTER TABLE docker_workers ADD COLUMN supports_downloads boolean NOT NULL DEFAULT false;

CREATE TABLE worker_downloads (
    id uuid PRIMARY KEY DEFAULT gen_random_uuid(),
    node text NOT NULL REFERENCES docker_workers(node),
    profile text NOT NULL,
    revision text NOT NULL,
    profile_revision text NOT NULL,
    state text NOT NULL DEFAULT 'queued'
        CHECK (state IN ('queued','downloading','cancelling','cancelled','failed','succeeded')),
    total_bytes bigint NOT NULL CHECK (total_bytes > 0),
    cached_bytes bigint NOT NULL DEFAULT 0 CHECK (cached_bytes BETWEEN 0 AND total_bytes),
    detail text NOT NULL DEFAULT '',
    created_at timestamptz NOT NULL DEFAULT clock_timestamp(),
    updated_at timestamptz NOT NULL DEFAULT clock_timestamp()
);
CREATE UNIQUE INDEX worker_downloads_active_node ON worker_downloads(node)
    WHERE state IN ('queued','downloading','cancelling');

CREATE TABLE worker_download_requests (
    key text PRIMARY KEY,
    digest bytea NOT NULL,
    download_id uuid NOT NULL REFERENCES worker_downloads(id)
);

CREATE TABLE worker_download_events (
    id bigint GENERATED ALWAYS AS IDENTITY PRIMARY KEY,
    download_id uuid NOT NULL REFERENCES worker_downloads(id),
    state text NOT NULL,
    actor text NOT NULL,
    at timestamptz NOT NULL DEFAULT clock_timestamp()
);

CREATE FUNCTION audit_worker_download() RETURNS trigger LANGUAGE plpgsql AS $$
BEGIN
    IF TG_OP = 'INSERT' OR OLD.state IS DISTINCT FROM NEW.state THEN
        INSERT INTO worker_download_events(download_id,state,actor)
        VALUES (NEW.id,NEW.state,COALESCE(NULLIF(current_setting('gridhelm.actor',true),''),'worker '||NEW.node));
    END IF;
    RETURN NEW;
END;
$$;
CREATE TRIGGER worker_download_audit AFTER INSERT OR UPDATE ON worker_downloads
    FOR EACH ROW EXECUTE FUNCTION audit_worker_download();
