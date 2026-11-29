package main

import (
	"context"
	"errors"
	"flag"
	"log"
	"os"
	"os/signal"
	"syscall"

	"github.com/ThomasHeinThura/gridhelm/internal/agent"
	"github.com/ThomasHeinThura/gridhelm/internal/config"
)

const version = "0.0.0-dev"

func main() {
	path := flag.String("config", "agent.yaml", "agent YAML config")
	flag.Parse()
	ctx, stop := signal.NotifyContext(context.Background(), os.Interrupt, syscall.SIGTERM)
	defer stop()
	if err := run(ctx, *path); err != nil {
		log.Fatal(err)
	}
}

func run(ctx context.Context, path string) error {
	var settings struct {
		ServerAddr  string `yaml:"server_addr"`
		ModelServer string `yaml:"model_server"`
		NodeName    string `yaml:"node_name"`
	}
	if err := config.Load(path, &settings); err != nil {
		return err
	}
	config.Override(&settings.ServerAddr, "GRIDHELM_SERVER_ADDR")
	config.Override(&settings.NodeName, "GRIDHELM_NODE_NAME")
	if settings.ServerAddr == "" {
		return errors.New("server_addr is required")
	}
	if settings.NodeName == "" {
		name, err := os.Hostname()
		if err != nil {
			return err
		}
		settings.NodeName = name
	}
	config.Override(&settings.ModelServer, "GRIDHELM_MODEL_SERVER")
	return agent.Run(ctx, settings.ServerAddr, settings.NodeName, version, settings.ModelServer)
}
