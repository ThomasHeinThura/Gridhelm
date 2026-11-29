ALTER TABLE training_jobs
    ADD COLUMN mlflow_run_id text UNIQUE CHECK (mlflow_run_id ~ '^[0-9a-f]{32}$'),
    ADD COLUMN mlflow_create_attempted boolean NOT NULL DEFAULT false,
    ADD COLUMN mlflow_checked_at timestamptz;
CREATE INDEX training_jobs_untracked ON training_jobs(mlflow_checked_at NULLS FIRST,id) WHERE mlflow_run_id IS NULL;
