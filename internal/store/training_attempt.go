package store

import (
	"context"
	"errors"

	"github.com/ThomasHeinThura/gridhelm/internal/dataset"
	"github.com/ThomasHeinThura/gridhelm/plugins/engine/vllm"
	"github.com/ThomasHeinThura/gridhelm/plugins/runtime/docker"
	"github.com/ThomasHeinThura/gridhelm/plugins/tracing/mlflow"
	pb "github.com/ThomasHeinThura/gridhelm/proto/agent/v1"
	"github.com/jackc/pgx/v5"
)

const (
	cpuTrainingMemory = docker.CPUTrainingMemory
	cpuTrainingDisk   = docker.CPUTrainingDisk
)

var ErrTrainingStop = errors.New("training stop does not match an owned attempt")
var ErrTrainingAdapterStorage = errors.New("training adapter storage unavailable")

// All callers hold the docker_workers row lock while checking or reserving a node.
func workerOccupied(ctx context.Context, tx pgx.Tx, node string) (bool, error) {
	var occupied bool
	err := tx.QueryRow(ctx, `SELECT EXISTS(SELECT FROM deployments WHERE node=$1 AND state<>'stopped')
		OR EXISTS(SELECT FROM worker_downloads WHERE node=$1 AND `+downloadActive+`)
		OR EXISTS(SELECT FROM training_attempts WHERE node=$1 AND stopped_at IS NULL)`, node).Scan(&occupied)
	return occupied, err
}

func (s Store) syncTraining(ctx context.Context, tx pgx.Tx, sample *pb.WorkerSample) (*pb.DesiredTraining, error) {
	if stop := sample.TrainingStopped; stop != nil {
		outcome := stop.Outcome
		if outcome == "" {
			outcome = "cancelled"
		}
		var jobID, state, previous, adapter, config, checkpoint, testSHA string
		var saved *mlflow.EvaluationSummary
		var stopped bool
		err := tx.QueryRow(ctx, `SELECT j.id::text,j.state,a.stopped_at IS NOT NULL,coalesce(a.outcome,'cancelled'),
			coalesce(a.adapter_sha256,''),coalesce(a.config_sha256,''),coalesce(a.checkpoint_sha256,''),
			coalesce(j.test_sha256,''),a.evaluation
			FROM training_attempts a JOIN training_jobs j ON j.id=a.job_id WHERE a.node=$1 AND a.id=$2
			FOR UPDATE OF a,j`, sample.Node, stop.AttemptId).
			Scan(&jobID, &state, &stopped, &previous, &adapter, &config, &checkpoint, &testSHA, &saved)
		if errors.Is(err, pgx.ErrNoRows) {
			return nil, ErrTrainingStop
		}
		if err != nil {
			return nil, err
		}
		var evaluation *mlflow.EvaluationSummary
		if e := stop.Evaluation; e != nil {
			if outcome != "succeeded" || testSHA == "" || e.TestSha256 != testSHA || !docker.ValidTrainingEvaluation(e) {
				return nil, ErrTrainingStop
			}
			evaluation = &mlflow.EvaluationSummary{
				TestSHA256: e.TestSha256, ReportSHA256: e.ReportSha256, Samples: e.Samples,
				BaseExactMatches: e.BaseExactMatches, CandidateExactMatches: e.CandidateExactMatches,
				BaseMeanLatencyNS: e.BaseMeanLatencyNs, CandidateMeanLatencyNS: e.CandidateMeanLatencyNs, Promotable: e.Promotable,
			}
		} else if testSHA != "" && outcome == "succeeded" {
			return nil, ErrTrainingStop
		}
		var files dataset.AdapterFiles
		if export := stop.AdapterExport; export != nil {
			files = dataset.AdapterFiles{Config: export.Config, Weights: export.Weights}
			if evaluation == nil || !evaluation.Promotable || !files.Verify(stop.ConfigSha256, stop.AdapterSha256) {
				return nil, ErrTrainingStop
			}
		}
		sameEvaluation := saved == nil && evaluation == nil || saved != nil && evaluation != nil && *saved == *evaluation
		if stopped && previous == outcome && adapter == stop.AdapterSha256 &&
			config == stop.ConfigSha256 && checkpoint == stop.CheckpointSha256 && sameEvaluation {
			return nil, nil
		}
		if stopped || state == "assigned" && outcome == "cancelled" ||
			state != "assigned" && state != "cancelling" {
			return nil, ErrTrainingStop
		}
		if state == "cancelling" {
			state = "cancelled"
		} else {
			state = outcome
		}
		stageAdapter := stop.AdapterExport != nil && state == "succeeded"
		if stageAdapter {
			if s.TrainingArtifacts == nil {
				return nil, ErrTrainingAdapterStorage
			}
			if err := s.TrainingArtifacts.PublishTrainingAdapter(stop.AttemptId, files, stop.ConfigSha256, stop.AdapterSha256); err != nil {
				return nil, errors.Join(ErrTrainingAdapterStorage, err)
			}
		}
		if _, err := tx.Exec(ctx, `UPDATE training_attempts SET stopped_at=clock_timestamp(),outcome=$2,
			adapter_sha256=nullif($3,''),config_sha256=nullif($4,''),checkpoint_sha256=nullif($5,''),
			evaluation=nullif($6::jsonb,'null'::jsonb),adapter_staged_at=CASE WHEN $7 THEN clock_timestamp() END WHERE id=$1`,
			stop.AttemptId, outcome, stop.AdapterSha256, stop.ConfigSha256, stop.CheckpointSha256, evaluation, stageAdapter); err != nil {
			return nil, err
		}
		_, err = tx.Exec(ctx, "UPDATE training_jobs SET state=$2,updated_at=clock_timestamp() WHERE id=$1", jobID, state)
		return nil, err
	}

	readiness := sample.TrainingReadiness
	if readiness == nil {
		return nil, nil
	}
	var assignment pb.DesiredTraining
	err := tx.QueryRow(ctx, `SELECT a.id::text,j.id::text,j.dataset_id::text,j.recipe,j.base_revision,j.train_sha256,
		a.reserved_memory_bytes,a.reserved_disk_bytes,j.state='cancelling',coalesce(prior.id::text,''),
		coalesce(prior.checkpoint_sha256,''),coalesce(j.test_sha256,'')
		FROM training_attempts a JOIN training_jobs j ON j.id=a.job_id
		LEFT JOIN training_attempts prior ON prior.id=j.resume_from_attempt WHERE a.node=$1 AND a.stopped_at IS NULL`, sample.Node).
		Scan(&assignment.AttemptId, &assignment.JobId, &assignment.DatasetId, &assignment.Recipe, &assignment.BaseRevision,
			&assignment.TrainSha256, &assignment.MemoryBytes, &assignment.DiskBytes, &assignment.Cancel,
			&assignment.ResumeAttemptId, &assignment.ResumeCheckpointSha256, &assignment.TestSha256)
	if err == nil {
		if assignment.TestSha256 != "" && !readiness.SupportsEvaluation {
			return nil, nil
		}
		return &assignment, nil
	}
	if !errors.Is(err, pgx.ErrNoRows) {
		return nil, err
	}
	if sample.ProfileRevision != vllm.Revision || !sample.GetCacheComplete() || sample.DownloadBytes != 0 ||
		sample.AvailableMemory < cpuTrainingMemory+docker.MemoryHeadroom || readiness.ArtifactDiskBytes < cpuTrainingDisk {
		return nil, nil
	}
	var fresh bool
	if err := tx.QueryRow(ctx, "SELECT last_seen>=clock_timestamp()-interval '30 seconds' FROM nodes WHERE name=$1", sample.Node).Scan(&fresh); err != nil || !fresh {
		return nil, err
	}
	occupied, err := workerOccupied(ctx, tx, sample.Node)
	if err != nil || occupied {
		return nil, err
	}
	err = tx.QueryRow(ctx, `SELECT j.id::text,j.dataset_id::text,j.recipe,j.base_revision,j.train_sha256,
		coalesce(prior.id::text,''),coalesce(prior.checkpoint_sha256,''),coalesce(j.test_sha256,'')
		FROM training_jobs j LEFT JOIN training_attempts prior ON prior.id=j.resume_from_attempt
		WHERE j.state='queued' AND (j.recipe=$1 OR ($4 AND j.recipe=$5))
			AND j.base_revision=$2 AND (prior.id IS NULL OR prior.node=$3)
		ORDER BY j.created_at,j.id LIMIT 1 FOR UPDATE OF j SKIP LOCKED`,
		CPUTrainingRecipe, vllm.Commit, sample.Node, readiness.SupportsEvaluation, CPUEvaluationRecipe).
		Scan(&assignment.JobId, &assignment.DatasetId, &assignment.Recipe, &assignment.BaseRevision, &assignment.TrainSha256,
			&assignment.ResumeAttemptId, &assignment.ResumeCheckpointSha256, &assignment.TestSha256)
	if errors.Is(err, pgx.ErrNoRows) {
		return nil, nil
	}
	if err != nil {
		return nil, err
	}
	assignment.MemoryBytes, assignment.DiskBytes = cpuTrainingMemory, cpuTrainingDisk
	err = tx.QueryRow(ctx, `INSERT INTO training_attempts(job_id,node,reserved_memory_bytes,reserved_disk_bytes)
		VALUES($1,$2,$3,$4) RETURNING id::text`, assignment.JobId, sample.Node, assignment.MemoryBytes, assignment.DiskBytes).
		Scan(&assignment.AttemptId)
	if err != nil {
		return nil, err
	}
	_, err = tx.Exec(ctx, "UPDATE training_jobs SET state='assigned',updated_at=clock_timestamp() WHERE id=$1", assignment.JobId)
	return &assignment, err
}
