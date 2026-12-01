package store

import (
	"crypto/sha256"
	"errors"
	"fmt"
	"os"
	"path/filepath"
	"strings"
	"testing"

	"github.com/ThomasHeinThura/gridhelm/internal/dataset"
	"github.com/ThomasHeinThura/gridhelm/plugins/engine/vllm"
	"github.com/ThomasHeinThura/gridhelm/plugins/runtime/docker"
	pb "github.com/ThomasHeinThura/gridhelm/proto/agent/v1"
	"google.golang.org/protobuf/proto"
)

func TestManagedEvaluationAndCandidateLifecycle(t *testing.T) {
	db, ctx := testStore(t)
	if err := db.Migrate(ctx); err != nil {
		t.Fatal(err)
	}
	if _, err := db.Pool.Exec(ctx, `INSERT INTO projects(name) VALUES ('alpha');
		INSERT INTO project_memberships(project,issuer,subject,role) VALUES ('alpha','issuer','manager','manager')`); err != nil {
		t.Fatal(err)
	}
	actor := Actor{"issuer", "manager"}
	datasetID := trainingDataset(t, db, ctx, "alpha", "evaluation", 4)
	req := TrainingRequest{DatasetID: datasetID, Recipe: "qwen3-0.6b-cpu-lora-eval-v1", Key: "eval"}
	if _, err := db.QueueTraining(ctx, "alpha", actor, req); !errors.Is(err, ErrEvaluationDataset) {
		t.Fatalf("evaluation without held-out split: %v", err)
	}
	testDigest := strings.Repeat("2", 64)
	if _, err := db.Pool.Exec(ctx, `UPDATE dataset_versions SET splits=splits ||
		jsonb_build_object('test', jsonb_build_object('rows',2,'bytes',100,'sha256',$2::text)) WHERE id=$1`, datasetID, testDigest); err != nil {
		t.Fatal(err)
	}
	job, err := db.QueueTraining(ctx, "alpha", actor, req)
	if err != nil || job.Recipe != req.Recipe || job.TestSHA256 != testDigest || job.Evaluation != nil {
		t.Fatalf("evaluation admission: %+v, %v", job, err)
	}
	if err := db.RecordHeartbeat(ctx, &pb.Heartbeat{NodeName: "worker", AgentVersion: "test", MemoryTotalBytes: 8 << 30}); err != nil {
		t.Fatal(err)
	}
	complete := true
	oldAgent := &pb.WorkerSample{Node: "worker", AvailableMemory: cpuTrainingMemory + docker.MemoryHeadroom,
		AvailableDisk: 8 << 30, ProfileRevision: vllm.Revision, CacheComplete: &complete,
		TrainingReadiness: &pb.TrainingReadiness{ArtifactDiskBytes: cpuTrainingDisk}}
	if desired, err := db.SyncDocker(ctx, oldAgent); err != nil || desired.Training != nil {
		t.Fatalf("legacy worker received an evaluation job: %v, %v", desired, err)
	}
	worker := proto.CloneOf(oldAgent)
	worker.TrainingReadiness.SupportsEvaluation = true
	desired, err := db.SyncDocker(ctx, worker)
	if err != nil || desired.GetTraining().GetJobId() != job.ID || desired.GetTraining().GetTestSha256() != testDigest {
		t.Fatalf("evaluation assignment: %v, %v", desired, err)
	}
	again, err := db.SyncDocker(ctx, worker)
	if err != nil || !proto.Equal(again.GetTraining(), desired.Training) {
		t.Fatalf("evaluation assignment on reconnect: %v, %v", again, err)
	}
	stop := &pb.TrainingStopped{AttemptId: desired.Training.AttemptId, Outcome: "succeeded",
		AdapterSha256: strings.Repeat("a", 64), ConfigSha256: strings.Repeat("b", 64)}
	worker.TrainingStopped = stop
	if _, err := db.SyncDocker(ctx, worker); !errors.Is(err, ErrTrainingStop) {
		t.Fatalf("success without evaluation evidence: %v", err)
	}
	evidence := &pb.TrainingEvaluation{TestSha256: testDigest, ReportSha256: strings.Repeat("c", 64),
		Samples: 2, BaseMeanLatencyNs: 200, CandidateMeanLatencyNs: 150, CandidateExactMatches: 1}
	stop.Evaluation = evidence
	evidence.Promotable = true
	if _, err := db.SyncDocker(ctx, worker); !errors.Is(err, ErrTrainingStop) {
		t.Fatalf("below-threshold success misreported as promotable: %v", err)
	}
	evidence.Promotable = false
	evidence.TestSha256 = strings.Repeat("d", 64)
	if _, err := db.SyncDocker(ctx, worker); !errors.Is(err, ErrTrainingStop) {
		t.Fatalf("success for wrong test split: %v", err)
	}
	evidence.TestSha256 = testDigest
	stop.AdapterExport = &pb.TrainingAdapter{Config: []byte("config"), Weights: []byte("weights")}
	if _, err := db.SyncDocker(ctx, worker); !errors.Is(err, ErrTrainingStop) {
		t.Fatalf("below-threshold adapter export accepted: %v", err)
	}
	stop.AdapterExport = nil
	for range 2 {
		if _, err := db.SyncDocker(ctx, worker); err != nil {
			t.Fatal("terminal evaluation or replay failed", err)
		}
	}
	evidence.ReportSha256 = strings.Repeat("e", 64)
	if _, err := db.SyncDocker(ctx, worker); !errors.Is(err, ErrTrainingStop) {
		t.Fatalf("conflicting terminal report replaced evidence: %v", err)
	}
	got, err := db.TrainingJob(ctx, "alpha", actor, job.ID)
	if err != nil || got.State != "succeeded" || got.Evaluation == nil || got.Evaluation.Promotable ||
		got.Evaluation.ReportSHA256 != strings.Repeat("c", 64) || got.Evaluation.CandidateExactMatches != 1 {
		t.Fatalf("below-threshold result was not retained: %+v, %v", got, err)
	}

	dir := filepath.Join(t.TempDir(), "artifacts")
	if err := os.Mkdir(dir, 0700); err != nil {
		t.Fatal(err)
	}
	db.TrainingArtifacts, err = dataset.Open(dir)
	if err != nil {
		t.Fatal(err)
	}
	defer db.TrainingArtifacts.Close()
	for _, cancel := range []bool{false, true} {
		req.Key = fmt.Sprintf("export-%t", cancel)
		next, err := db.QueueTraining(ctx, "alpha", actor, req)
		if err != nil {
			t.Fatal(err)
		}
		worker.TrainingStopped = nil
		desired, err := db.SyncDocker(ctx, worker)
		if err != nil || desired.GetTraining().GetJobId() != next.ID {
			t.Fatalf("adapter export assignment: %v, %v", desired, err)
		}
		attempt := desired.Training.AttemptId
		if cancel {
			if _, err := db.CancelTraining(ctx, "alpha", actor, next.ID); err != nil {
				t.Fatal(err)
			}
		}
		config, weights := []byte("config"), []byte("weights")
		worker.TrainingStopped = &pb.TrainingStopped{
			AttemptId: attempt, Outcome: "succeeded",
			ConfigSha256: fmt.Sprintf("%x", sha256.Sum256(config)), AdapterSha256: fmt.Sprintf("%x", sha256.Sum256(weights)),
			Evaluation: &pb.TrainingEvaluation{
				TestSha256: testDigest, ReportSha256: strings.Repeat("f", 64), Samples: 2,
				CandidateExactMatches: 2, BaseMeanLatencyNs: 200, CandidateMeanLatencyNs: 150, Promotable: true,
			},
			AdapterExport: &pb.TrainingAdapter{Config: config, Weights: []byte("altered")},
		}
		if _, err := db.SyncDocker(ctx, worker); !errors.Is(err, ErrTrainingStop) {
			t.Fatalf("changed adapter bytes accepted: %v", err)
		}
		worker.TrainingStopped.AdapterExport.Weights = weights
		for range 2 {
			if _, err := db.SyncDocker(ctx, worker); err != nil {
				t.Fatal("accepted adapter export or replay failed", err)
			}
		}
		result, err := db.TrainingJob(ctx, "alpha", actor, next.ID)
		if err != nil || result.AdapterStaged == cancel {
			t.Fatalf("incorrect staging state cancel=%t: %+v, %v", cancel, result, err)
		}
		files, err := db.TrainingArtifacts.TrainingAdapter(attempt, worker.TrainingStopped.ConfigSha256, worker.TrainingStopped.AdapterSha256)
		if cancel && !errors.Is(err, os.ErrNotExist) ||
			!cancel && (err != nil || string(files.Weights) != string(weights)) {
			t.Fatalf("incorrect persistent adapter cancel=%t: %v", cancel, err)
		}
		if !cancel {
			if _, err := db.Pool.Exec(ctx, "UPDATE training_jobs SET mlflow_run_id=$2 WHERE id=$1", next.ID, strings.Repeat("a", 32)); err != nil {
				t.Fatal(err)
			}
			if _, err := db.Pool.Exec(ctx, "UPDATE training_attempts SET mlflow_evaluation_logged_at=now(),mlflow_model_version='1' WHERE id=$1", attempt); err != nil {
				t.Fatal(err)
			}
		}
	}
	if _, err := db.PlaceCandidate(ctx, "alpha", actor, job.ID, "candidate"); !errors.Is(err, ErrForbidden) {
		t.Fatal("project manager without operator role admitted", err)
	}
	if _, err := db.Pool.Exec(ctx, "INSERT INTO portal_roles VALUES ('issuer','manager','operator')"); err != nil {
		t.Fatal(err)
	}
	if _, err := db.PlaceCandidate(ctx, "beta", actor, job.ID, "candidate"); !errors.Is(err, ErrForbidden) {
		t.Fatal("other project admitted", err)
	}
	if _, err := db.PlaceCandidate(ctx, "alpha", actor, job.ID, "candidate"); !errors.Is(err, ErrTrainingCandidate) {
		t.Fatal("below-threshold candidate admitted", err)
	}
	var candidateJob string
	if err := db.Pool.QueryRow(ctx, "SELECT id::text FROM training_jobs WHERE idempotency_key='export-false'").Scan(&candidateJob); err != nil {
		t.Fatal(err)
	}
	if _, err := db.PlaceCandidate(ctx, "alpha", actor, candidateJob, "candidate"); !errors.Is(err, docker.ErrCapacity) {
		t.Fatal("candidate admitted to old worker", err)
	}
	worker.TrainingStopped = nil
	worker.TrainingReadiness.SupportsLoraServing = true
	if _, err := db.SyncDocker(ctx, worker); err != nil {
		t.Fatal(err)
	}
	deployment, err := db.PlaceCandidate(ctx, "alpha", actor, candidateJob, "candidate")
	if err != nil || deployment.CandidateAttempt == "" {
		t.Fatal("registered candidate not admitted", deployment, err)
	}
	desired, err = db.SyncDocker(ctx, worker)
	if err != nil || desired.GetAdapter().GetAttemptId() != deployment.CandidateAttempt || !desired.CacheOnly {
		t.Fatal("incomplete candidate assignment", desired, err)
	}
	worker.DeploymentId, worker.State, worker.Endpoint = deployment.ID, "ready", "http://127.0.0.1:11434"
	if _, err := db.SyncDocker(ctx, worker); err != nil {
		t.Fatal(err)
	}
	if status, err := db.Status(ctx, deployment.Name); err != nil || status.State != "failed" || status.Endpoint != "" {
		t.Fatal("unattested candidate reported ready", status, err)
	}
	worker.DeploymentAdapter = desired.Adapter
	if _, err := db.SyncDocker(ctx, worker); err != nil {
		t.Fatal(err)
	}
	if status, err := db.Status(ctx, deployment.Name); err != nil || status.State != "ready" {
		t.Fatal("attested candidate failed readiness", status, err)
	}
	if _, err := db.Publish(ctx, "candidate-alias", deployment.Name); !errors.Is(err, ErrConflict) {
		t.Fatal("unscoped candidate publication allowed", err)
	}
	if _, err := db.Stage(ctx, "candidate-alias", deployment.Name); !errors.Is(err, ErrConflict) {
		t.Fatal("unscoped candidate staging allowed", err)
	}
	checkCandidatePublication(t, db, ctx, actor, deployment)
}
