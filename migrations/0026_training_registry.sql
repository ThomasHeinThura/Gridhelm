ALTER TABLE training_attempts
    ADD COLUMN mlflow_registry_checked_at timestamptz,
    ADD COLUMN mlflow_version_create_attempted boolean NOT NULL DEFAULT false,
    ADD COLUMN mlflow_model_version text CHECK (
        mlflow_model_version IS NULL OR (
            mlflow_model_version ~ '^[1-9][0-9]*$'
            AND adapter_staged_at IS NOT NULL AND mlflow_evaluation_logged_at IS NOT NULL
        )
    );

CREATE INDEX training_adapter_unregistered ON training_attempts(mlflow_registry_checked_at NULLS FIRST,id)
    WHERE adapter_staged_at IS NOT NULL AND mlflow_evaluation_logged_at IS NOT NULL AND mlflow_model_version IS NULL;
