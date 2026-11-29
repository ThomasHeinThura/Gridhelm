ALTER TABLE dataset_versions
    ADD CONSTRAINT dataset_versions_project_id UNIQUE(project,id);

CREATE TABLE training_jobs (
    id uuid PRIMARY KEY DEFAULT gen_random_uuid(),
    project text NOT NULL,
    dataset_id uuid NOT NULL,
    recipe text NOT NULL,
    base_revision text NOT NULL CHECK (base_revision ~ '^[0-9a-f]{40}$'),
    train_sha256 text NOT NULL CHECK (train_sha256 ~ '^[0-9a-f]{64}$'),
    idempotency_key text NOT NULL,
    request_digest bytea NOT NULL CHECK (octet_length(request_digest)=32),
    issuer text NOT NULL,
    creator text NOT NULL,
    state text NOT NULL DEFAULT 'queued' CHECK (state IN ('queued','cancelled')),
    created_at timestamptz NOT NULL DEFAULT clock_timestamp(),
    updated_at timestamptz NOT NULL DEFAULT clock_timestamp(),
    UNIQUE(project,idempotency_key),
    FOREIGN KEY(project,dataset_id) REFERENCES dataset_versions(project,id)
);
CREATE INDEX training_jobs_project_created ON training_jobs(project,created_at DESC,id DESC);
CREATE INDEX training_jobs_dataset ON training_jobs(project,dataset_id);
