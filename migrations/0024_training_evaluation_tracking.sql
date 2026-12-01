ALTER TABLE training_attempts
    ADD COLUMN mlflow_evaluation_checked_at timestamptz,
    ADD COLUMN mlflow_evaluation_logged_at timestamptz CHECK (
        mlflow_evaluation_logged_at IS NULL OR evaluation IS NOT NULL
    );

CREATE INDEX training_evaluation_untracked ON training_attempts(mlflow_evaluation_checked_at NULLS FIRST,id)
    WHERE evaluation IS NOT NULL AND mlflow_evaluation_logged_at IS NULL;
