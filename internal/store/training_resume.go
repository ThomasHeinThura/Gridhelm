package store

import (
	"context"
	"errors"
	"fmt"
	"regexp"

	"github.com/jackc/pgx/v5"
)

var checkpointDigest = regexp.MustCompile(`^[0-9a-f]{64}$`)
var ErrTrainingResumeRequest = errors.New("resume requires a verified checkpoint digest and an idempotency key")
var ErrTrainingCheckpoint = errors.New("no matching verified checkpoint is available for this job")

type TrainingResumeRequest struct {
	CheckpointSHA256 string `json:"checkpoint_sha256"`
	Key              string `json:"idempotency_key"`
}

func (s Store) ResumeTraining(ctx context.Context, project string, actor Actor, id string, req TrainingResumeRequest) (TrainingJob, error) {
	tx, err := s.Pool.Begin(ctx)
	if err != nil {
		return TrainingJob{}, err
	}
	defer tx.Rollback(ctx)
	if err := projectAccess(ctx, tx, project, actor, true); err != nil {
		return TrainingJob{}, err
	}
	if !checkpointDigest.MatchString(req.CheckpointSHA256) || !downloadKey.MatchString(req.Key) {
		return TrainingJob{}, ErrTrainingResumeRequest
	}
	job, err := scanTrainingJob(tx.QueryRow(ctx, "SELECT "+trainingFields+" FROM training_jobs WHERE project=$1 AND id=$2 FOR UPDATE", project, id))
	if err != nil {
		return TrainingJob{}, err
	}
	var recorded string
	err = tx.QueryRow(ctx, "SELECT checkpoint_sha256 FROM training_resume_requests WHERE job_id=$1 AND idempotency_key=$2", id, req.Key).Scan(&recorded)
	if err == nil {
		if recorded == req.CheckpointSHA256 {
			return job, nil
		}
		return TrainingJob{}, fmt.Errorf("%w: idempotency key already used to resume a different checkpoint", ErrConflict)
	}
	if !errors.Is(err, pgx.ErrNoRows) {
		return TrainingJob{}, err
	}
	if (job.State != "cancelled" && job.State != "failed") || job.CheckpointSHA256 != req.CheckpointSHA256 {
		return TrainingJob{}, ErrTrainingCheckpoint
	}
	_, err = tx.Exec(ctx, `INSERT INTO training_resume_requests(job_id,idempotency_key,source_attempt,checkpoint_sha256,issuer,actor)
		VALUES($1,$2,$3,$4,$5,$6)`, job.ID, req.Key, job.AttemptID, req.CheckpointSHA256, actor.Issuer, actor.Subject)
	if err != nil {
		return TrainingJob{}, err
	}
	job, err = scanTrainingJob(tx.QueryRow(ctx, `UPDATE training_jobs SET state='queued',resume_from_attempt=$2,updated_at=clock_timestamp()
		WHERE id=$1 RETURNING `+trainingFields, job.ID, job.AttemptID))
	if err != nil {
		return TrainingJob{}, err
	}
	return job, tx.Commit(ctx)
}
