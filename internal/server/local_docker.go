package server

import (
	"context"
	"errors"
	"net"
	"net/url"
	"regexp"

	"github.com/ThomasHeinThura/gridhelm/internal/store"
	pb "github.com/ThomasHeinThura/gridhelm/proto/agent/v1"
	"google.golang.org/grpc/codes"
	"google.golang.org/grpc/status"
)

type LocalDocker struct {
	pb.UnimplementedLocalDockerServiceServer
	DB        store.Store
	Authorize func(context.Context, string) error
}

var workID = regexp.MustCompile(`^[0-9a-f]{8}(-[0-9a-f]{4}){3}-[0-9a-f]{12}$`)

func (s LocalDocker) Sync(ctx context.Context, r *pb.WorkerSample) (*pb.DesiredContainer, error) {
	if s.Authorize != nil {
		if err := s.Authorize(ctx, r.Node); err != nil {
			return nil, err
		}
	}
	if r.TrainingReadiness != nil || r.TrainingStopped != nil {
		if s.Authorize == nil {
			return nil, status.Error(codes.PermissionDenied, "training requires an enrolled worker")
		}
		if r.TrainingReadiness.GetArtifactDiskBytes() < 0 ||
			r.TrainingStopped != nil && (!workID.MatchString(r.TrainingStopped.AttemptId) || r.DeploymentId != "" || r.Download != nil) {
			return nil, status.Error(codes.InvalidArgument, "invalid training observation")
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
		return nil, status.Error(codes.PermissionDenied, "training stop does not match a cancelled attempt assigned to this worker")
	}
	return desired, err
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
