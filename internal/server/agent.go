package server

import (
	"context"
	"errors"
	"io"
	"log"
	"regexp"
	"strings"
	"time"

	"google.golang.org/grpc"
	"google.golang.org/grpc/codes"
	"google.golang.org/grpc/status"

	agentv1 "github.com/ThomasHeinThura/gridhelm/proto/agent/v1"
)

type HeartbeatRecorder interface {
	RecordHeartbeat(context.Context, *agentv1.Heartbeat) error
}

type AgentService struct {
	agentv1.UnimplementedAgentServiceServer
	Recorder  HeartbeatRecorder
	Authorize func(context.Context, string) error
}

var nodeNamePattern = regexp.MustCompile(`^[A-Za-z0-9][A-Za-z0-9_.-]{0,252}$`)

func (s AgentService) Connect(stream grpc.BidiStreamingServer[agentv1.Heartbeat, agentv1.HeartbeatAck]) error {
	var nodeName string
	for {
		heartbeat, err := stream.Recv()
		if errors.Is(err, io.EOF) {
			return nil
		}
		if err != nil {
			return err
		}
		if s.Authorize != nil {
			if err := s.Authorize(stream.Context(), heartbeat.NodeName); err != nil {
				return err
			}
		}
		if err := validateHeartbeat(heartbeat); err != nil {
			return err
		}
		if nodeName != "" && nodeName != heartbeat.NodeName {
			return status.Error(codes.InvalidArgument, "node name changed on this stream")
		}
		nodeName = heartbeat.NodeName

		ctx, cancel := context.WithTimeout(stream.Context(), 5*time.Second)
		err = s.Recorder.RecordHeartbeat(ctx, heartbeat)
		cancel()
		if err != nil {
			log.Printf("record heartbeat for %s: %v", nodeName, err)
			return status.Error(codes.Unavailable, "could not record heartbeat")
		}
		if err := stream.Send(&agentv1.HeartbeatAck{}); err != nil {
			return err
		}
	}
}

func validateHeartbeat(heartbeat *agentv1.Heartbeat) error {
	if !nodeNamePattern.MatchString(heartbeat.NodeName) {
		return status.Error(codes.InvalidArgument, "invalid node name")
	}
	version := heartbeat.AgentVersion
	if strings.TrimSpace(version) == "" || len(version) > 128 || strings.ContainsRune(version, 0) {
		return status.Error(codes.InvalidArgument, "invalid agent version")
	}
	if heartbeat.MemoryTotalBytes <= 0 || heartbeat.MemoryUsedBytes < 0 || heartbeat.MemoryUsedBytes > heartbeat.MemoryTotalBytes {
		return status.Error(codes.InvalidArgument, "invalid node memory")
	}
	if heartbeat.GpuInventoryUnavailable && len(heartbeat.Devices) > 0 {
		return status.Error(codes.InvalidArgument, "unavailable inventory may not contain devices")
	}
	models := heartbeat.GetExternalModels().GetIds()
	if len(models) > 256 {
		return status.Error(codes.InvalidArgument, "too many external models")
	}
	for _, id := range models {
		if strings.TrimSpace(id) == "" || len(id) > 512 || strings.ContainsRune(id, 0) {
			return status.Error(codes.InvalidArgument, "invalid external model ID")
		}
	}
	ids := make(map[string]bool, len(heartbeat.Devices))
	indices := make(map[int32]bool, len(heartbeat.Devices))
	for _, device := range heartbeat.Devices {
		if device == nil || strings.TrimSpace(device.HardwareId) == "" || len(device.HardwareId) > 128 ||
			strings.TrimSpace(device.Model) == "" || len(device.Model) > 256 ||
			strings.ContainsRune(device.HardwareId, 0) || strings.ContainsRune(device.Model, 0) ||
			device.Index < 0 || device.GetMemoryTotalBytes() < 0 || ids[device.HardwareId] || indices[device.Index] {
			return status.Error(codes.InvalidArgument, "invalid or duplicate device")
		}
		ids[device.HardwareId] = true
		indices[device.Index] = true
	}
	return nil
}
