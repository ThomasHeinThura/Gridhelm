package store

import (
	"context"
	"errors"

	"github.com/ThomasHeinThura/gridhelm/plugins/tracing/mlflow"
	"github.com/jackc/pgx/v5"
)

func (s Store) ReconcileTrainingRun(ctx context.Context, client *mlflow.Client) error {
	var job mlflow.TrainingRun
	var attempted bool
	err := s.Pool.QueryRow(ctx, `SELECT j.id::text,j.dataset_id::text,j.recipe,j.base_revision,j.train_sha256,j.created_at,j.mlflow_create_attempted
		FROM training_jobs j WHERE j.mlflow_run_id IS NULL
		AND EXISTS(SELECT FROM training_attempts a WHERE a.job_id=j.id)
		ORDER BY j.mlflow_checked_at NULLS FIRST,j.id LIMIT 1`).
		Scan(&job.JobID, &job.DatasetID, &job.Recipe, &job.BaseRevision, &job.TrainSHA256, &job.CreatedAt, &attempted)
	if errors.Is(err, pgx.ErrNoRows) {
		return nil
	}
	if err != nil {
		return err
	}
	if _, err := s.Pool.Exec(ctx, "UPDATE training_jobs SET mlflow_checked_at=clock_timestamp() WHERE id=$1", job.JobID); err != nil {
		return err
	}
	id, err := client.Find(ctx, job)
	if err != nil {
		return err
	}
	if id == "" {
		if attempted {
			return nil
		}
		tag, err := s.Pool.Exec(ctx, `UPDATE training_jobs SET mlflow_create_attempted=true
			WHERE id=$1 AND mlflow_run_id IS NULL AND NOT mlflow_create_attempted`, job.JobID)
		if err != nil || tag.RowsAffected() == 0 {
			return err
		}
		// A lost create response is reconciled by job tag. Never create a second run.
		id, err = client.Create(ctx, job)
		if err != nil {
			return err
		}
	}
	_, err = s.Pool.Exec(ctx, "UPDATE training_jobs SET mlflow_run_id=$2 WHERE id=$1 AND mlflow_run_id IS NULL", job.JobID, id)
	return err
}

func (s Store) ReconcileTrainingEvaluation(ctx context.Context, client *mlflow.Client) error {
	var e mlflow.Evaluation
	err := s.Pool.QueryRow(ctx, `SELECT j.id::text,j.dataset_id::text,j.recipe,j.base_revision,j.train_sha256,
		j.mlflow_run_id,a.id::text,a.adapter_sha256,a.config_sha256,a.stopped_at,a.evaluation
		FROM training_attempts a JOIN training_jobs j ON j.id=a.job_id
		WHERE a.evaluation IS NOT NULL AND a.mlflow_evaluation_logged_at IS NULL
		AND j.mlflow_run_id IS NOT NULL AND j.state='succeeded'
		ORDER BY a.mlflow_evaluation_checked_at NULLS FIRST,a.id LIMIT 1`).
		Scan(&e.JobID, &e.DatasetID, &e.Recipe, &e.BaseRevision, &e.TrainSHA256, &e.RunID,
			&e.AttemptID, &e.AdapterSHA256, &e.ConfigSHA256, &e.EvaluatedAt, &e.Summary)
	if errors.Is(err, pgx.ErrNoRows) {
		return nil
	}
	if err != nil {
		return err
	}
	if _, err := s.Pool.Exec(ctx, "UPDATE training_attempts SET mlflow_evaluation_checked_at=clock_timestamp() WHERE id=$1", e.AttemptID); err != nil {
		return err
	}
	e.EvaluatedAt = e.EvaluatedAt.UTC()
	if err := client.EnsureEvaluation(ctx, e); err != nil {
		return err
	}
	_, err = s.Pool.Exec(ctx, `UPDATE training_attempts SET mlflow_evaluation_logged_at=clock_timestamp()
		WHERE id=$1 AND mlflow_evaluation_logged_at IS NULL`, e.AttemptID)
	return err
}
