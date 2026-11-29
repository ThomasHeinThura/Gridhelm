ALTER TABLE training_jobs DROP CONSTRAINT training_jobs_state_check;
ALTER TABLE training_jobs ADD CONSTRAINT training_jobs_state_check
    CHECK (state IN ('queued','assigned','cancelling','cancelled'));
CREATE INDEX training_jobs_queue ON training_jobs(created_at,id) WHERE state='queued';

CREATE TABLE training_attempts (
    id uuid PRIMARY KEY DEFAULT gen_random_uuid(),
    job_id uuid NOT NULL REFERENCES training_jobs(id),
    node text NOT NULL REFERENCES docker_workers(node),
    reserved_memory_bytes bigint NOT NULL CHECK (reserved_memory_bytes > 0),
    reserved_disk_bytes bigint NOT NULL CHECK (reserved_disk_bytes > 0),
    started_at timestamptz NOT NULL DEFAULT clock_timestamp(),
    stopped_at timestamptz
);
CREATE UNIQUE INDEX training_attempts_live_node ON training_attempts(node) WHERE stopped_at IS NULL;
CREATE UNIQUE INDEX training_attempts_live_job ON training_attempts(job_id) WHERE stopped_at IS NULL;
