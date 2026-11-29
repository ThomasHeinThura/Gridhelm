package server

import (
	"context"
	"errors"
	"net"
	"testing"
	"time"

	"google.golang.org/grpc"
	"google.golang.org/grpc/codes"
	"google.golang.org/grpc/credentials/insecure"
	"google.golang.org/grpc/status"

	agentv1 "github.com/ThomasHeinThura/gridhelm/proto/agent/v1"
)

type recordFunc func(context.Context, *agentv1.Heartbeat) error

func (f recordFunc) RecordHeartbeat(ctx context.Context, h *agentv1.Heartbeat) error {
	return f(ctx, h)
}

func TestConnect(t *testing.T) {
	server := grpc.NewServer()
	recorded := make(chan *agentv1.Heartbeat, 3)
	agentv1.RegisterAgentServiceServer(server, AgentService{Recorder: recordFunc(func(_ context.Context, h *agentv1.Heartbeat) error {
		if h.NodeName == "failing" {
			return errors.New("database unavailable")
		}
		recorded <- h
		return nil
	})})
	listener, err := net.Listen("tcp", "127.0.0.1:0")
	if err != nil {
		t.Fatal(err)
	}
	t.Cleanup(server.Stop)
	go server.Serve(listener)
	conn, err := grpc.NewClient(listener.Addr().String(), grpc.WithTransportCredentials(insecure.NewCredentials()))
	if err != nil {
		t.Fatal(err)
	}
	t.Cleanup(func() { conn.Close() })
	client := agentv1.NewAgentServiceClient(conn)
	ctx, cancel := context.WithTimeout(context.Background(), 5*time.Second)
	defer cancel()

	stream, err := client.Connect(ctx)
	if err != nil {
		t.Fatal(err)
	}
	send := func(stream grpc.BidiStreamingClient[agentv1.Heartbeat, agentv1.HeartbeatAck], h *agentv1.Heartbeat, want codes.Code) {
		t.Helper()
		if err := stream.Send(h); err != nil {
			t.Fatal(err)
		}
		_, err := stream.Recv()
		if status.Code(err) != want {
			t.Fatalf("receive got %v, want code %v", err, want)
		}
	}
	h := &agentv1.Heartbeat{NodeName: "node-1", AgentVersion: "dev", MemoryTotalBytes: 128, MemoryUsedBytes: 32}
	send(stream, h, codes.OK)
	h.MemoryUsedBytes = 64
	send(stream, h, codes.OK)
	for _, want := range []int64{32, 64} {
		select {
		case got := <-recorded:
			if got.NodeName != "node-1" || got.MemoryUsedBytes != want {
				t.Fatalf("recorded %+v, want used = %d", got, want)
			}
		default:
			t.Fatal("ack was sent before heartbeat was recorded")
		}
	}

	h.NodeName = "other-node"
	send(stream, h, codes.InvalidArgument)
	h.NodeName = "node-1"
	h.Devices = []*agentv1.Device{{HardwareId: "one", Model: "GPU"}, {HardwareId: "two", Model: "GPU"}}
	stream, err = client.Connect(ctx)
	if err != nil {
		t.Fatal(err)
	}
	send(stream, h, codes.InvalidArgument)

	h.NodeName, h.Devices = "failing", nil
	stream, err = client.Connect(ctx)
	if err != nil {
		t.Fatal(err)
	}
	send(stream, h, codes.Unavailable)
	if len(recorded) != 0 {
		t.Fatal("an invalid heartbeat was recorded")
	}
}
