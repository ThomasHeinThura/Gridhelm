ALTER TABLE docker_workers ADD COLUMN download_bytes bigint NOT NULL DEFAULT 0 CHECK (download_bytes >= 0);
