ALTER TABLE training_jobs ADD COLUMN resume_from_attempt uuid REFERENCES training_attempts(id);

CREATE TABLE training_resume_requests (
    job_id uuid NOT NULL REFERENCES training_jobs(id),
    idempotency_key text NOT NULL,
    source_attempt uuid NOT NULL REFERENCES training_attempts(id),
    checkpoint_sha256 text NOT NULL CHECK (checkpoint_sha256 ~ '^[0-9a-f]{64}$'),
    issuer text NOT NULL,
    actor text NOT NULL,
    created_at timestamptz NOT NULL DEFAULT clock_timestamp(),
    PRIMARY KEY(job_id,idempotency_key)
);
CREATE INDEX training_attempts_latest ON training_attempts(job_id,started_at DESC,id DESC);
