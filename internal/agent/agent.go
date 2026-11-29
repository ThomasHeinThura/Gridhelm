package agent

import (
	"context"
	"errors"
	"log"
	"net"
	"net/http"
	"os"
	"time"

	"github.com/ThomasHeinThura/gridhelm/plugins/runtime/docker"
	agentv1 "github.com/ThomasHeinThura/gridhelm/proto/agent/v1"
	"google.golang.org/grpc"
	"google.golang.org/grpc/credentials/insecure"
)

const heartbeatInterval = 10 * time.Second

func Run(ctx context.Context, addr, nodeName, version, modelServer string) error {

	endpoint, err := modelsURL(modelServer)
	if err != nil {
		return err
	}
	creds := insecure.NewCredentials()
	if dir := os.Getenv("GRIDHELM_WORKER_PKI_DIR"); dir != "" {
		creds, err = workerCredentials(ctx, dir, addr, nodeName)
		if err != nil {
			return err
		}
	}
	conn, err := grpc.NewClient(addr, grpc.WithTransportCredentials(creds))
	if err != nil {
		return err
	}
	defer conn.Close()

	if network := os.Getenv("GRIDHELM_LOCAL_DOCKER_NETWORK"); network != "" {
		host, _, err := net.SplitHostPort(addr)
		if err != nil || (host != "host.docker.internal" && !net.ParseIP(host).IsLoopback()) {
			return errors.New("managed local Docker requires a laptop-local server address")
		}
		worker, err := docker.Open(ctx, nodeName, network)
		if err != nil {
			return err
		}
		openCtx, cancel := context.WithTimeout(ctx, 20*time.Second)
		trainer, err := docker.OpenTraining(openCtx, worker, os.Getenv("GRIDHELM_WORKER_PKI_DIR") != "")
		cancel()
		if err != nil {
			worker.Close()
			return err
		}
		if trainer != nil {
			defer trainer.Close()
		}
		client := agentv1.NewLocalDockerServiceClient(conn)
		activation := newActivation(nodeName, func(call context.Context, req *agentv1.ActivationRequest) (*agentv1.DesiredContainer, error) {
			return client.Activate(call, req)
		})
		if worker.ActivationEndpoint != "" {
			listener, err := net.Listen("tcp", ":11435")
			if err != nil {
				worker.Close()
				return err
			}
			proxy := &http.Server{Handler: activation, ReadHeaderTimeout: 5 * time.Second, IdleTimeout: 30 * time.Second}
			defer proxy.Close()
			go func() {
				if err := proxy.Serve(listener); err != nil && !errors.Is(err, http.ErrServerClosed) {
					log.Printf("activation proxy stopped")
				}
			}()
		}
		done := make(chan struct{})
		go func() {
			defer close(done)
			defer worker.Close()
			manageDocker(ctx, client, worker, activation, trainer)
		}()
		defer func() { <-done }()
	}
	client := agentv1.NewAgentServiceClient(conn)
	for ctx.Err() == nil {
		err := sendHeartbeats(ctx, client, nodeName, version, endpoint)
		if ctx.Err() != nil {
			break
		}
		log.Printf("heartbeat stream ended: %v; reconnecting", err)
		select {
		case <-time.After(time.Second):
		case <-ctx.Done():
		}
	}
	return nil
}

func sendHeartbeats(ctx context.Context, client agentv1.AgentServiceClient, nodeName, version, endpoint string) error {
	ctx, cancel := context.WithCancel(ctx)
	defer cancel()
	stream, err := client.Connect(ctx)
	if err != nil {
		return err
	}
	ticker := time.NewTicker(heartbeatInterval)
	defer ticker.Stop()
	for {
		heartbeat, err := sample(ctx, nodeName, version)
		if err != nil {
			return err
		}
		if endpoint != "" {
			heartbeat.ExternalModels, err = discoverModels(ctx, endpoint)
			if err != nil {
				log.Printf("external model inventory unavailable: %v", err)
			}
		}
		if err := stream.Send(heartbeat); err != nil {
			return err
		}
		if _, err := stream.Recv(); err != nil {
			return err
		}
		select {
		case <-ticker.C:
		case <-ctx.Done():
			return ctx.Err()
		}
	}
}
