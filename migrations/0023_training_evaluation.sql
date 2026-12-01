ALTER TABLE training_jobs
    ADD COLUMN test_sha256 text CHECK (test_sha256 ~ '^[0-9a-f]{64}$'),
    ADD CONSTRAINT training_jobs_evaluation_input CHECK (
        (recipe = 'qwen3-0.6b-cpu-lora-eval-v1') = (test_sha256 IS NOT NULL)
    );

ALTER TABLE training_attempts
    ADD COLUMN evaluation jsonb CHECK (
        evaluation IS NULL OR (outcome IS NOT DISTINCT FROM 'succeeded' AND jsonb_typeof(evaluation) = 'object')
    );
