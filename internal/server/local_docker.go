package server

import (
	"context"
	"crypto/sha256"
	"encoding/hex"
	"errors"
	"io"
	"net"
	"net/url"
	"regexp"

	"github.com/ThomasHeinThura/gridhelm/internal/store"
	"github.com/ThomasHeinThura/gridhelm/plugins/runtime/docker"
	pb "github.com/ThomasHeinThura/gridhelm/proto/agent/v1"
	"google.golang.org/grpc/codes"
	"google.golang.org/grpc/status"
	"google.golang.org/protobuf/proto"
)

type LocalDocker struct {
	pb.UnimplementedLocalDockerServiceServer
	DB        store.Store
	Authorize func(context.Context, string) error
}

var workID = regexp.MustCompile(`^[0-9a-f]{8}(-[0-9a-f]{4}){3}-[0-9a-f]{12}$`)
var trainingDigest = regexp.MustCompile(`^[0-9a-f]{64}$`)

func (s LocalDocker) Sync(ctx context.Context, r *pb.WorkerSample) (*pb.DesiredContainer, error) {
	if s.Authorize != nil {
		if err := s.Authorize(ctx, r.Node); err != nil {
			return nil, err
		}
	}
	if a := r.DeploymentAdapter; a != nil {
		if s.Authorize == nil {
			return nil, status.Error(codes.PermissionDenied, "adapter serving requires an enrolled worker")
		}
		if r.DeploymentId == "" || r.State != "ready" || !r.GetTrainingReadiness().GetSupportsLoraServing() ||
			!workID.MatchString(a.AttemptId) || !trainingDigest.MatchString(a.AdapterSha256) || !trainingDigest.MatchString(a.ConfigSha256) {
			return nil, status.Error(codes.InvalidArgument, "invalid adapter serving observation")
		}
	}
	if r.TrainingReadiness != nil || r.TrainingStopped != nil {
		if s.Authorize == nil {
			return nil, status.Error(codes.PermissionDenied, "training requires an enrolled worker")
		}
		ready := r.TrainingReadiness
		stagedID, stagedDigest := ready.GetStagedAttemptId(), ready.GetStagedTrainSha256()
		if ready.GetArtifactDiskBytes() < 0 ||
			(stagedID != "" || stagedDigest != "") && (!workID.MatchString(stagedID) || !trainingDigest.MatchString(stagedDigest)) ||
			ready.GetStagedTestSha256() != "" && (!ready.GetSupportsEvaluation() || stagedID == "" ||
				!trainingDigest.MatchString(ready.GetStagedTestSha256())) ||
			r.TrainingStopped != nil && (!validTrainingStop(r.TrainingStopped) || r.DeploymentId != "" || r.Download != nil) {
			return nil, status.Error(codes.InvalidArgument, "invalid training observation")
		}
		if ready != nil && s.DB.TrainingArtifacts == nil {
			// Preserve recovery of an assigned attempt while closing new admission.
			r = proto.CloneOf(r)
			r.TrainingReadiness.ArtifactDiskBytes = 0
		}
	}
	if r.ActivationEndpoint != "" {
		u, e := url.Parse(r.ActivationEndpoint)
		public, pe := url.Parse(r.ProxyEndpoint)
		if e != nil || u.Scheme != "http" || !regexp.MustCompile(`^[a-zA-Z0-9][a-zA-Z0-9_.-]{0,127}$`).MatchString(u.Hostname()) || u.Port() != "11435" || u.Path != "" || u.User != nil || u.RawQuery != "" || u.Fragment != "" || pe != nil || public.Scheme != "http" || !net.ParseIP(public.Hostname()).IsLoopback() || public.Port() == "" || public.User != nil || public.Path != "" || public.RawQuery != "" || public.Fragment != "" {
			return nil, status.Error(codes.InvalidArgument, "invalid activation proxy endpoint")
		}
	}
	if r.Generation < 0 || !nodeNamePattern.MatchString(r.Node) || r.DownloadBytes < 0 || r.AvailableDisk < 0 || r.AvailableMemory < 0 || len(r.ProfileRevision) > 256 || len(r.Detail) > 4096 {
		return nil, status.Error(codes.InvalidArgument, "invalid worker sample")
	}
	if d := r.Download; d != nil {
		if !r.SupportsDownloads || !workID.MatchString(d.Id) || len(d.Detail) > 4096 || d.VerifiedBytes < 0 || r.DeploymentId != "" {
			return nil, status.Error(codes.InvalidArgument, "invalid download observation")
		}
		switch d.State {
		case "downloading", "succeeded", "failed", "cancelled":
		default:
			return nil, status.Error(codes.InvalidArgument, "invalid download state")
		}
	}
	if r.DeploymentId != "" {
		if !workID.MatchString(r.DeploymentId) {
			return nil, status.Error(codes.InvalidArgument, "invalid workload ID")
		}
		switch r.State {
		case "failed":
		case "ready", "starting":
			if r.Stopping {
				return nil, status.Error(codes.InvalidArgument, "invalid running observation")
			}
		case "idle":
			if r.Stopping {
				return nil, status.Error(codes.InvalidArgument, "invalid idle observation")
			}
		case "draining":
		case "stopped":
			if !r.Stopping {
				return nil, status.Error(codes.InvalidArgument, "unexpected stopped observation")
			}
		default:
			return nil, status.Error(codes.InvalidArgument, "invalid workload state")
		}
		if r.State == "ready" {
			u, e := url.Parse(r.Endpoint)
			if e != nil || u.Scheme != "http" || !net.ParseIP(u.Hostname()).IsLoopback() || u.Port() == "" || u.User != nil {
				return nil, status.Error(codes.InvalidArgument, "invalid local endpoint")
			}
		}
	}
	desired, err := s.DB.SyncDocker(ctx, r)
	if errors.Is(err, store.ErrTrainingStop) {
		return nil, status.Error(codes.PermissionDenied, "training stop does not match an attempt assigned to this worker")
	}
	if errors.Is(err, store.ErrTrainingAdapterStorage) {
		return nil, status.Error(codes.Unavailable, "training adapter storage unavailable")
	}
	if err != nil {
		return nil, err
	}
	work := desired.Training
	ready := r.TrainingReadiness
	if work != nil && !work.Cancel {
		sameAttempt := ready.GetStagedAttemptId() == work.AttemptId
		if !sameAttempt || ready.GetStagedTrainSha256() != work.TrainSha256 {
			work.TrainSplit, err = s.readTrainingSplit(work.DatasetId, "train", work.TrainSha256, store.CPUTrainingSplitMaxBytes)
			if err != nil {
				return nil, err
			}
		}
		if work.TestSha256 != "" && (!sameAttempt || ready.GetStagedTestSha256() != work.TestSha256) {
			work.TestSplit, err = s.readTrainingSplit(work.DatasetId, "test", work.TestSha256, docker.CPUEvaluationSplitMax)
		}
		work.ExportAdapter = work.TestSha256 != "" && ready.GetSupportsAdapterExport() && s.DB.TrainingArtifacts != nil
		if err != nil {
			return nil, err
		}
	}
	return desired, nil
}

func validTrainingStop(stop *pb.TrainingStopped) bool {
	if !workID.MatchString(stop.AttemptId) ||
		stop.CheckpointSha256 != "" && !trainingDigest.MatchString(stop.CheckpointSha256) {
		return false
	}
	switch stop.Outcome {
	case "succeeded":
		return stop.CheckpointSha256 == "" && trainingDigest.MatchString(stop.AdapterSha256) && trainingDigest.MatchString(stop.ConfigSha256) &&
			(stop.Evaluation == nil || docker.ValidTrainingEvaluation(stop.Evaluation)) &&
			(stop.AdapterExport == nil || stop.GetEvaluation().GetPromotable())
	case "", "cancelled", "failed":
		return stop.AdapterSha256 == "" && stop.ConfigSha256 == "" && stop.Evaluation == nil && stop.AdapterExport == nil
	default:
		return false
	}
}

func (s LocalDocker) readTrainingSplit(datasetID, split, digest string, limit int64) ([]byte, error) {
	const unavailable = "training split unavailable"
	if s.DB.TrainingArtifacts == nil {
		return nil, status.Error(codes.Unavailable, unavailable)
	}
	f, err := s.DB.TrainingArtifacts.Split(datasetID, split)
	if err != nil {
		return nil, status.Error(codes.Unavailable, unavailable)
	}
	defer f.Close()
	info, err := f.Stat()
	if err != nil || !info.Mode().IsRegular() {
		return nil, status.Error(codes.Unavailable, unavailable)
	}
	data, err := io.ReadAll(io.LimitReader(f, limit+1))
	if err != nil {
		return nil, status.Error(codes.Unavailable, unavailable)
	}
	sum := sha256.Sum256(data)
	if len(data) == 0 || int64(len(data)) > limit || hex.EncodeToString(sum[:]) != digest {
		return nil, status.Error(codes.DataLoss, "training split failed verification")
	}
	return data, nil
}

func (s LocalDocker) Activate(ctx context.Context, r *pb.ActivationRequest) (*pb.DesiredContainer, error) {
	if s.Authorize != nil {
		if err := s.Authorize(ctx, r.Node); err != nil {
			return nil, err
		}
	}
	if !nodeNamePattern.MatchString(r.Node) || !workID.MatchString(r.DeploymentId) || r.Generation < 0 {
		return nil, status.Error(codes.InvalidArgument, "invalid activation identity")
	}
	if _, err := s.DB.Activate(store.WithOperator(ctx, "worker "+r.Node), "", r.Node, r.DeploymentId, r.Generation); err != nil {
		return nil, status.Error(codes.Unavailable, "activation unavailable")
	}
	return &pb.DesiredContainer{}, nil
}
