package store

import (
	"bytes"
	"context"
	"crypto/sha256"
	"errors"
	"fmt"
	"time"

	"github.com/ThomasHeinThura/gridhelm/plugins/engine/vllm"
	"github.com/ThomasHeinThura/gridhelm/plugins/runtime/docker"
	"github.com/ThomasHeinThura/gridhelm/plugins/tracing/mlflow"
	"github.com/jackc/pgx/v5"
)

const (
	CPUTrainingRecipe        = docker.CPUTrainingRecipe
	CPUEvaluationRecipe      = docker.CPUEvaluationRecipe
	CPUTrainingSplitMaxBytes = docker.CPUTrainingSplitMax
)

var ErrTrainingRequest = errors.New("training requires a valid dataset version, CPU LoRA recipe and idempotency key")
var ErrTrainingDataset = errors.New("the CPU LoRA training split must contain four rows and fit in 1 MiB")
var ErrEvaluationDataset = errors.New("the CPU LoRA evaluation test split must contain two rows and fit in 16 KiB")

type TrainingRequest struct {
	DatasetID string `json:"dataset_id"`
	Recipe    string `json:"recipe"`
	Key       string `json:"idempotency_key"`
}

type TrainingJob struct {
	ID                     string                    `json:"id"`
	Project                string                    `json:"project"`
	DatasetID              string                    `json:"dataset_id"`
	Recipe                 string                    `json:"recipe"`
	BaseRevision           string                    `json:"base_revision"`
	MLflowRunID            string                    `json:"mlflow_run_id,omitempty"`
	AttemptID              string                    `json:"attempt_id,omitempty"`
	CheckpointSHA256       string                    `json:"checkpoint_sha256,omitempty"`
	TrainSHA256            string                    `json:"train_sha256"`
	TestSHA256             string                    `json:"test_sha256,omitempty"`
	Evaluation             *mlflow.EvaluationSummary `json:"evaluation,omitempty"`
	MLflowEvaluationLogged bool                      `json:"mlflow_evaluation_logged,omitempty"`
	AdapterStaged          bool                      `json:"adapter_staged,omitempty"`
	Candidate              *mlflow.CandidateRef      `json:"candidate,omitempty"`
	State                  string                    `json:"state"`
	CreatedAt              time.Time                 `json:"created_at"`
	UpdatedAt              time.Time                 `json:"updated_at"`
}

const latestTrainingAttempt = " FROM training_attempts WHERE job_id=training_jobs.id ORDER BY started_at DESC,id DESC LIMIT 1"
const trainingFields = "id::text,project,dataset_id::text,recipe,base_revision,train_sha256,state,created_at,updated_at," +
	"coalesce((SELECT id::text" + latestTrainingAttempt + "),'')," +
	"coalesce((SELECT checkpoint_sha256" + latestTrainingAttempt + "),''),coalesce(mlflow_run_id,'')," +
	"coalesce(test_sha256,''),(SELECT evaluation" + latestTrainingAttempt + ")," +
	"coalesce((SELECT mlflow_evaluation_logged_at IS NOT NULL" + latestTrainingAttempt + "),false)," +
	"coalesce((SELECT adapter_staged_at IS NOT NULL" + latestTrainingAttempt + "),false)," +
	"coalesce((SELECT mlflow_model_version" + latestTrainingAttempt + "), '')"

func scanTrainingJob(row pgx.Row) (TrainingJob, error) {
	var job TrainingJob
	var version string
	err := row.Scan(&job.ID, &job.Project, &job.DatasetID, &job.Recipe, &job.BaseRevision,
		&job.TrainSHA256, &job.State, &job.CreatedAt, &job.UpdatedAt, &job.AttemptID, &job.CheckpointSHA256, &job.MLflowRunID,
		&job.TestSHA256, &job.Evaluation, &job.MLflowEvaluationLogged, &job.AdapterStaged, &version)
	if version != "" {
		job.Candidate = &mlflow.CandidateRef{Name: mlflow.CandidateName(job.ID), Version: version}
	}
	return job, err
}

func (s Store) QueueTraining(ctx context.Context, project string, actor Actor, req TrainingRequest) (TrainingJob, error) {
	tx, err := s.Pool.Begin(ctx)
	if err != nil {
		return TrainingJob{}, err
	}
	defer tx.Rollback(ctx)
	if err := projectAccess(ctx, tx, project, actor, true); err != nil {
		return TrainingJob{}, err
	}
	if !DownloadID.MatchString(req.DatasetID) || !downloadKey.MatchString(req.Key) ||
		req.Recipe != CPUTrainingRecipe && req.Recipe != CPUEvaluationRecipe {
		return TrainingJob{}, ErrTrainingRequest
	}
	digest := sha256.Sum256([]byte(req.DatasetID + "\x00" + req.Recipe))
	d, err := readDataset(tx.QueryRow(ctx, "SELECT "+datasetFields+" FROM dataset_versions WHERE project=$1 AND id=$2", project, req.DatasetID))
	if err != nil {
		return TrainingJob{}, err
	}
	split := d.Splits["train"]
	if split.Rows != 4 || split.Bytes < 1 || split.Bytes > CPUTrainingSplitMaxBytes {
		return TrainingJob{}, ErrTrainingDataset
	}
	var testSHA string
	if req.Recipe == CPUEvaluationRecipe {
		test := d.Splits["test"]
		if test.Rows != 2 || test.Bytes < 1 || test.Bytes > docker.CPUEvaluationSplitMax {
			return TrainingJob{}, ErrEvaluationDataset
		}
		testSHA = test.SHA256
	}
	job, err := scanTrainingJob(tx.QueryRow(ctx, `INSERT INTO training_jobs
		(project,dataset_id,recipe,base_revision,train_sha256,idempotency_key,request_digest,issuer,creator,test_sha256)
		VALUES($1,$2,$3,$4,$5,$6,$7,$8,$9,nullif($10,'')) ON CONFLICT(project,idempotency_key) DO NOTHING RETURNING `+trainingFields,
		project, req.DatasetID, req.Recipe, vllm.Commit, split.SHA256, req.Key, digest[:], actor.Issuer, actor.Subject, testSHA))
	if errors.Is(err, pgx.ErrNoRows) {
		var id string
		var stored []byte
		err := tx.QueryRow(ctx, "SELECT id::text,request_digest FROM training_jobs WHERE project=$1 AND idempotency_key=$2", project, req.Key).Scan(&id, &stored)
		if err != nil {
			return TrainingJob{}, err
		}
		if !bytes.Equal(stored, digest[:]) {
			return TrainingJob{}, fmt.Errorf("%w: idempotency key already used for a different training job", ErrConflict)
		}
		return scanTrainingJob(tx.QueryRow(ctx, "SELECT "+trainingFields+" FROM training_jobs WHERE project=$1 AND id=$2", project, id))
	}
	if err != nil {
		return TrainingJob{}, err
	}
	return job, tx.Commit(ctx)
}

func (s Store) TrainingJobs(ctx context.Context, project string, actor Actor) ([]TrainingJob, error) {
	tx, err := s.Pool.Begin(ctx)
	if err != nil {
		return nil, err
	}
	defer tx.Rollback(ctx)
	if err := projectAccess(ctx, tx, project, actor, false); err != nil {
		return nil, err
	}
	rows, err := tx.Query(ctx, "SELECT "+trainingFields+" FROM training_jobs WHERE project=$1 ORDER BY created_at DESC,id DESC LIMIT 100", project)
	if err != nil {
		return nil, err
	}
	return pgx.CollectRows(rows, func(row pgx.CollectableRow) (TrainingJob, error) {
		return scanTrainingJob(row)
	})
}

func (s Store) TrainingJob(ctx context.Context, project string, actor Actor, id string) (TrainingJob, error) {
	tx, err := s.Pool.Begin(ctx)
	if err != nil {
		return TrainingJob{}, err
	}
	defer tx.Rollback(ctx)
	if err := projectAccess(ctx, tx, project, actor, false); err != nil {
		return TrainingJob{}, err
	}
	return scanTrainingJob(tx.QueryRow(ctx, "SELECT "+trainingFields+" FROM training_jobs WHERE project=$1 AND id=$2", project, id))
}

func (s Store) CancelTraining(ctx context.Context, project string, actor Actor, id string) (TrainingJob, error) {
	tx, err := s.Pool.Begin(ctx)
	if err != nil {
		return TrainingJob{}, err
	}
	defer tx.Rollback(ctx)
	if err := projectAccess(ctx, tx, project, actor, true); err != nil {
		return TrainingJob{}, err
	}
	job, err := scanTrainingJob(tx.QueryRow(ctx, `UPDATE training_jobs SET state=CASE state WHEN 'queued' THEN 'cancelled' ELSE 'cancelling' END,updated_at=clock_timestamp()
		WHERE project=$1 AND id=$2 AND state IN ('queued','assigned') RETURNING `+trainingFields, project, id))
	if errors.Is(err, pgx.ErrNoRows) {
		return scanTrainingJob(tx.QueryRow(ctx, "SELECT "+trainingFields+" FROM training_jobs WHERE project=$1 AND id=$2 AND state IN ('cancelled','cancelling')", project, id))
	}
	if err != nil {
		return TrainingJob{}, err
	}
	return job, tx.Commit(ctx)
}
