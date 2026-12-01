package server

import (
	"bytes"
	"context"
	"crypto/sha256"
	"fmt"
	"os"
	"path/filepath"
	"strings"
	"testing"

	"github.com/ThomasHeinThura/gridhelm/internal/dataset"
	"github.com/ThomasHeinThura/gridhelm/internal/store"
	pb "github.com/ThomasHeinThura/gridhelm/proto/agent/v1"
	"google.golang.org/grpc/codes"
	"google.golang.org/grpc/status"
	"google.golang.org/protobuf/proto"
)

func TestTrainingSyncRequiresEnrollment(t *testing.T) {
	for _, msg := range []*pb.WorkerSample{
		{Node: "worker", TrainingReadiness: &pb.TrainingReadiness{}},
		{Node: "worker", TrainingStopped: &pb.TrainingStopped{AttemptId: "00000000-0000-0000-0000-000000000000"}},
	} {
		if _, err := (LocalDocker{}).Sync(t.Context(), msg); status.Code(err) != codes.PermissionDenied {
			t.Fatal("plaintext training accepted", err)
		}
	}
	service := LocalDocker{Authorize: func(context.Context, string) error { return nil }}
	msg := &pb.WorkerSample{Node: "worker", TrainingReadiness: &pb.TrainingReadiness{ArtifactDiskBytes: -1}}
	if _, err := service.Sync(t.Context(), msg); status.Code(err) != codes.InvalidArgument {
		t.Fatal("invalid artifact disk accepted", err)
	}
	msg = &pb.WorkerSample{Node: "worker", TrainingStopped: &pb.TrainingStopped{AttemptId: "invalid"}}
	if _, err := service.Sync(t.Context(), msg); status.Code(err) != codes.InvalidArgument {
		t.Fatal("invalid attempt identity accepted", err)
	}
}

func TestTrainingSplitChecksBoundAndDigest(t *testing.T) {
	root := filepath.Join(t.TempDir(), "artifacts")
	if err := os.Mkdir(root, 0700); err != nil {
		t.Fatal(err)
	}
	artifacts, err := dataset.Open(root)
	if err != nil {
		t.Fatal(err)
	}
	defer artifacts.Close()
	service := LocalDocker{DB: store.Store{TrainingArtifacts: artifacts}}
	id := "00000000-0000-0000-0000-000000000001"
	input := []byte("{\"prompt\":\"fixture\",\"response\":\"answer\"}\n")
	work := &pb.DesiredTraining{DatasetId: id, TrainSha256: fmt.Sprintf("%x", sha256.Sum256(input))}
	if _, err := service.readTrainingSplit(work.DatasetId, "train", work.TrainSha256, store.CPUTrainingSplitMaxBytes); status.Code(err) != codes.Unavailable {
		t.Fatal("missing split", err)
	}
	dir := filepath.Join(root, "version-"+id)
	if err := os.Mkdir(dir, 0700); err != nil {
		t.Fatal(err)
	}
	path := filepath.Join(dir, "train.jsonl")
	if err := os.WriteFile(path, input, 0600); err != nil {
		t.Fatal(err)
	}
	if data, err := service.readTrainingSplit(work.DatasetId, "train", work.TrainSha256, store.CPUTrainingSplitMaxBytes); err != nil || !bytes.Equal(input, data) {
		t.Fatal("verified split was not returned", err)
	}
	corrupt := bytes.Clone(input)
	corrupt[1] ^= 1
	for _, invalid := range [][]byte{corrupt, make([]byte, store.CPUTrainingSplitMaxBytes+1)} {
		if err := os.WriteFile(path, invalid, 0600); err != nil {
			t.Fatal(err)
		}
		if data, err := service.readTrainingSplit(work.DatasetId, "train", work.TrainSha256, store.CPUTrainingSplitMaxBytes); status.Code(err) != codes.DataLoss || data != nil {
			t.Fatal("unverified input sent", err)
		}
	}
}

func TestTrainingStopEvidenceShape(t *testing.T) {
	good := strings.Repeat("a", 64)
	id := "00000000-0000-0000-0000-000000000001"
	for _, trial := range []struct {
		stop *pb.TrainingStopped
		want bool
	}{
		{&pb.TrainingStopped{AttemptId: id, Outcome: "succeeded", AdapterSha256: good, ConfigSha256: good}, true},
		{&pb.TrainingStopped{AttemptId: id, Outcome: "succeeded", AdapterSha256: good}, false},
		{&pb.TrainingStopped{AttemptId: id, Outcome: "failed", AdapterSha256: good}, false},
		{&pb.TrainingStopped{AttemptId: id, Outcome: "cancelled", CheckpointSha256: good}, true},
		{&pb.TrainingStopped{AttemptId: id, Outcome: "cancelled", CheckpointSha256: "wrong"}, false},
		{&pb.TrainingStopped{AttemptId: id, Outcome: "unknown"}, false},
	} {
		if validTrainingStop(trial.stop) != trial.want {
			t.Fatalf("incorrect validation for %v", trial.stop)
		}
	}
}

func TestTrainingAdapterExportFitsDefaultGRPCMessageLimit(t *testing.T) {
	id, digest := "00000000-0000-0000-0000-000000000001", strings.Repeat("f", 64)
	sample := &pb.WorkerSample{Node: "worker",
		TrainingStopped: &pb.TrainingStopped{AttemptId: id, Outcome: "succeeded",
			AdapterSha256: digest, ConfigSha256: digest,
			Evaluation: &pb.TrainingEvaluation{
				TestSha256: digest, ReportSha256: digest, Samples: 2, CandidateExactMatches: 2,
				BaseMeanLatencyNs: 1, CandidateMeanLatencyNs: 2, Promotable: true,
			},
			AdapterExport: &pb.TrainingAdapter{
				Config: make([]byte, dataset.AdapterConfigMax), Weights: make([]byte, dataset.AdapterBundleMax-dataset.AdapterConfigMax),
			},
		},
	}
	if !validTrainingStop(sample.TrainingStopped) || proto.Size(sample) >= 4<<20 {
		t.Fatal("qualified export exceeds the existing gRPC limit")
	}
	sample.TrainingStopped.Evaluation.CandidateExactMatches = 0
	sample.TrainingStopped.Evaluation.Promotable = false
	if validTrainingStop(sample.TrainingStopped) {
		t.Fatal("below-threshold export passed the service boundary")
	}
}
