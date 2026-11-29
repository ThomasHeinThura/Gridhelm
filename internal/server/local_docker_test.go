package server

import (
	"context"
	"testing"

	pb "github.com/ThomasHeinThura/gridhelm/proto/agent/v1"
	"google.golang.org/grpc/codes"
	"google.golang.org/grpc/status"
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
