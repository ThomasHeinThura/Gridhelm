package store

import (
	"context"
	"errors"
	"fmt"

	"github.com/ThomasHeinThura/gridhelm/plugins/engine/vllm"
	"github.com/ThomasHeinThura/gridhelm/plugins/runtime/docker"
	"github.com/jackc/pgx/v5"
)

var ErrTrainingCandidate = errors.New("training job has no verified registered candidate")

type candidatePlacement struct {
	project, job string
	actor        Actor
}

func (s Store) PlaceCandidate(ctx context.Context, project string, actor Actor, job, name string) (Deployment, error) {
	return s.place(ctx, DeployRequest{Name: name, Profile: vllm.Profile, Memory: vllm.MemoryMin, Disk: docker.DiskMin}, false,
		&candidatePlacement{project: project, job: job, actor: actor})
}

func requireProjectOperator(ctx context.Context, tx pgx.Tx, project string, actor Actor) error {
	if err := projectAccess(ctx, tx, project, actor, true); err != nil {
		return err
	}
	var role string
	err := tx.QueryRow(ctx, "SELECT role FROM portal_roles WHERE issuer=$1 AND subject=$2 FOR SHARE", actor.Issuer, actor.Subject).Scan(&role)
	if errors.Is(err, pgx.ErrNoRows) || err == nil && role != "operator" {
		return ErrForbidden
	}
	return err
}

func (s Store) placeCandidate(ctx context.Context, tx pgx.Tx, c *candidatePlacement, result *Deployment) error {
	if err := requireProjectOperator(ctx, tx, c.project, c.actor); err != nil {
		return err
	}
	var attempt, node, config, weights string
	err := tx.QueryRow(ctx, `SELECT a.id::text,a.node,a.config_sha256,a.adapter_sha256
		FROM training_attempts a JOIN training_jobs j ON j.id=a.job_id
		WHERE j.project=$1 AND j.id::text=$2 AND j.recipe=$3 AND j.state='succeeded' AND j.base_revision=$4
		  AND j.mlflow_run_id IS NOT NULL AND a.outcome='succeeded' AND a.mlflow_model_version IS NOT NULL
		  AND a.evaluation @> '{"promotable":true}'`, c.project, c.job, CPUEvaluationRecipe, vllm.Commit).
		Scan(&attempt, &node, &config, &weights)
	if errors.Is(err, pgx.ErrNoRows) {
		return ErrTrainingCandidate
	}
	if err != nil {
		return err
	}
	if s.TrainingArtifacts == nil {
		return ErrTrainingAdapterStorage
	}
	if _, err := s.TrainingArtifacts.TrainingAdapter(attempt, config, weights); err != nil {
		return fmt.Errorf("%w: candidate bytes failed verification", ErrTrainingAdapterStorage)
	}
	result.Node, result.CandidateAttempt = node, attempt
	return nil
}
