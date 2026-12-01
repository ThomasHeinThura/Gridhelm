ALTER TABLE training_attempts
    ADD COLUMN adapter_staged_at timestamptz CHECK (
        adapter_staged_at IS NULL OR (
            outcome IS NOT DISTINCT FROM 'succeeded' AND adapter_sha256 IS NOT NULL
            AND config_sha256 IS NOT NULL AND evaluation IS NOT NULL AND evaluation @> '{"promotable":true}'
        )
    );
