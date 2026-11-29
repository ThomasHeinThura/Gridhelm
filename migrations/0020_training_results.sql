ALTER TABLE training_jobs DROP CONSTRAINT training_jobs_state_check;
ALTER TABLE training_jobs ADD CONSTRAINT training_jobs_state_check
    CHECK (state IN ('queued','assigned','cancelling','cancelled','succeeded','failed'));

ALTER TABLE training_attempts
    ADD COLUMN outcome text CHECK (outcome IN ('cancelled','succeeded','failed')),
    ADD COLUMN adapter_sha256 text CHECK (adapter_sha256 ~ '^[0-9a-f]{64}$'),
    ADD COLUMN config_sha256 text CHECK (config_sha256 ~ '^[0-9a-f]{64}$'),
    ADD COLUMN checkpoint_sha256 text CHECK (checkpoint_sha256 ~ '^[0-9a-f]{64}$');
