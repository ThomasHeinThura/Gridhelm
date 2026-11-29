ALTER TABLE docker_workers ADD COLUMN cache_complete boolean NOT NULL DEFAULT false;
ALTER TABLE deployments ADD COLUMN download_id uuid REFERENCES worker_downloads(id);
