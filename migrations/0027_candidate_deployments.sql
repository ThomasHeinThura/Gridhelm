ALTER TABLE docker_workers ADD COLUMN supports_lora_serving boolean NOT NULL DEFAULT false;

ALTER TABLE deployments ADD COLUMN candidate_attempt_id uuid REFERENCES training_attempts(id),
    ADD CONSTRAINT candidate_always_on CHECK (candidate_attempt_id IS NULL OR mode = 'always');
