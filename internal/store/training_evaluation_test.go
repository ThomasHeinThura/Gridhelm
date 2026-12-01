package store

import (
	"errors"
	"strings"
	"testing"

	"github.com/ThomasHeinThura/gridhelm/plugins/engine/vllm"
	"github.com/ThomasHeinThura/gridhelm/plugins/runtime/docker"
	pb "github.com/ThomasHeinThura/gridhelm/proto/agent/v1"
	"google.golang.org/protobuf/proto"
)

func TestManagedEvaluationRequiresHeldOutSplit(t *testing.T) {
	db, ctx := testStore(t)
	if err := db.Migrate(ctx); err != nil {
		t.Fatal(err)
	}
	if _, err := db.Pool.Exec(ctx, `INSERT INTO projects(name) VALUES ('alpha');
		INSERT INTO project_memberships(project,issuer,subject,role) VALUES ('alpha','issuer','manager','manager')`); err != nil {
		t.Fatal(err)
	}
	actor := Actor{"issuer", "manager"}
	dataset := trainingDataset(t, db, ctx, "alpha", "evaluation", 4)
	req := TrainingRequest{DatasetID: dataset, Recipe: "qwen3-0.6b-cpu-lora-eval-v1", Key: "eval"}
	if _, err := db.QueueTraining(ctx, "alpha", actor, req); !errors.Is(err, ErrEvaluationDataset) {
		t.Fatalf("evaluation without held-out split: %v", err)
	}
	testDigest := strings.Repeat("2", 64)
	if _, err := db.Pool.Exec(ctx, `UPDATE dataset_versions SET splits=splits ||
		jsonb_build_object('test', jsonb_build_object('rows',2,'bytes',100,'sha256',$2::text)) WHERE id=$1`, dataset, testDigest); err != nil {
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
}
