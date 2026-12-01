package main

import (
	"context"
	"errors"
	"flag"
	"log"
	"net"
	"net/http"
	"os"
	"os/signal"
	"path/filepath"
	"syscall"
	"time"

	"github.com/jackc/pgx/v5/pgxpool"
	"google.golang.org/grpc"
	"google.golang.org/grpc/credentials"

	"github.com/ThomasHeinThura/gridhelm/internal/api"
	"github.com/ThomasHeinThura/gridhelm/internal/config"
	"github.com/ThomasHeinThura/gridhelm/internal/dataset"
	"github.com/ThomasHeinThura/gridhelm/internal/server"
	"github.com/ThomasHeinThura/gridhelm/internal/store"
	"github.com/ThomasHeinThura/gridhelm/plugins/gateway/litellm"
	"github.com/ThomasHeinThura/gridhelm/plugins/tracing/mlflow"
	agentv1 "github.com/ThomasHeinThura/gridhelm/proto/agent/v1"
)

func main() {
	path := flag.String("config", "server.yaml", "server YAML config")
	flag.Parse()
	ctx, stop := signal.NotifyContext(context.Background(), os.Interrupt, syscall.SIGTERM)
	defer stop()
	if err := run(ctx, *path); err != nil {
		log.Fatal(err)
	}
}

func run(ctx context.Context, path string) error {
	var settings struct {
		DatabaseURL string `yaml:"database_url"`
		HTTPAddr    string `yaml:"http_addr"`
		GRPCAddr    string `yaml:"grpc_addr"`
	}
	if err := config.Load(path, &settings); err != nil {
		return err
	}
	config.Override(&settings.DatabaseURL, "GRIDHELM_DATABASE_URL")
	config.Override(&settings.HTTPAddr, "GRIDHELM_HTTP_ADDR")
	config.Override(&settings.GRPCAddr, "GRIDHELM_GRPC_ADDR")
	if settings.DatabaseURL == "" || settings.HTTPAddr == "" || settings.GRPCAddr == "" {
		return errors.New("database_url, http_addr and grpc_addr are required")
	}

	startup, cancel := context.WithTimeout(ctx, 30*time.Second)
	defer cancel()
	poolConfig, err := pgxpool.ParseConfig(settings.DatabaseURL)
	if err != nil {
		return errors.New("invalid database_url")
	}
	poolConfig.ConnConfig.ConnectTimeout = 5 * time.Second
	pool, err := pgxpool.NewWithConfig(startup, poolConfig)
	if err != nil {
		return err
	}
	defer pool.Close()
	db := store.Store{Pool: pool}
	if err := db.Migrate(startup); err != nil {
		return err
	}

	httpListener, err := net.Listen("tcp", settings.HTTPAddr)
	if err != nil {
		return err
	}
	defer httpListener.Close()
	grpcListener, err := net.Listen("tcp", settings.GRPCAddr)
	if err != nil {
		return err
	}
	defer grpcListener.Close()

	var options []grpc.ServerOption
	var enrollment *server.Enrollment
	var authorize func(context.Context, string) error
	if dir := os.Getenv("GRIDHELM_SERVER_PKI_DIR"); dir != "" {
		e, cfg, err := server.LoadEnrollment(dir, db)
		if err != nil {
			return err
		}
		enrollment = e
		authorize = e.Authorize
		options = append(options, grpc.Creds(credentials.NewTLS(cfg)))
	}
	grpcServer := grpc.NewServer(options...)
	if enrollment != nil {
		agentv1.RegisterEnrollmentServer(grpcServer, enrollment)
	}
	agentv1.RegisterAgentServiceServer(grpcServer, server.AgentService{Recorder: db, Authorize: authorize})
	defer grpcServer.Stop()
	handler := api.Handler(db)
	errs := make(chan error, 3)
	var projectHandler http.Handler
	var artifacts *dataset.Artifacts
	projectAddr := os.Getenv("GRIDHELM_PROJECT_ADDR")
	if projectAddr != "" {
		for _, listener := range []net.Listener{httpListener, grpcListener} {
			if !listener.Addr().(*net.TCPAddr).IP.IsLoopback() {
				return errors.New("project pilot requires private loopback control listeners")
			}
		}
		projectListen, err := net.Listen("tcp", projectAddr)
		if err != nil {
			return err
		}
		defer projectListen.Close()
		if !projectListen.Addr().(*net.TCPAddr).IP.IsLoopback() {
			return errors.New("project pilot requires a loopback listener")
		}
		gateway, err := litellm.New(os.Getenv("GRIDHELM_LOCAL_GATEWAY"), os.Getenv("LITELLM_MASTER_KEY"))
		if err != nil {
			return err
		}
		if dir := os.Getenv("GRIDHELM_DATASET_DIR"); dir != "" {
			artifacts, err = dataset.Open(dir)
			if err != nil {
				return err
			}
			defer artifacts.Close()
			if err := artifacts.ClearStaging(); err != nil {
				return err
			}
			db.TrainingArtifacts = artifacts
		}
		projects, err := api.ProjectHandler(startup, db, gateway, os.Getenv("GRIDHELM_OIDC_ISSUER"), os.Getenv("GRIDHELM_OIDC_AUDIENCE"), artifacts)
		if err != nil {
			return err
		}
		projectHandler = projects
		projectServer := &http.Server{Handler: projects, ReadHeaderTimeout: 5 * time.Second, WriteTimeout: 25 * time.Second}
		defer projectServer.Close()
		go func() { errs <- projectServer.Serve(projectListen) }()
	}
	if experiment := os.Getenv("GRIDHELM_MLFLOW_TRAINING_EXPERIMENT"); experiment != "" {
		client, err := mlflow.New(os.Getenv("GRIDHELM_MLFLOW_URL"), experiment)
		if err != nil {
			return err
		}
		loop, stop := context.WithCancel(ctx)
		done := make(chan struct{})
		go func() {
			defer close(done)
			ticker := time.NewTicker(2 * time.Second)
			defer ticker.Stop()
			for {
				select {
				case <-loop.Done():
					return
				case <-ticker.C:
					if err := db.ReconcileTrainingRun(loop, client); err != nil && loop.Err() == nil {
						log.Printf("training tracking reconciliation: %v", err)
					}
					if err := db.ReconcileTrainingEvaluation(loop, client); err != nil && loop.Err() == nil {
						log.Printf("training evaluation tracking reconciliation: %v", err)
					}
					if err := db.ReconcileTrainingCandidate(loop, client); err != nil && loop.Err() == nil {
						log.Printf("training candidate registry reconciliation: %v", err)
					}
				}
			}
		}()
		defer func() { stop(); <-done }()
	}
	if os.Getenv("GRIDHELM_LOCAL_DOCKER") == "1" {
		for _, listener := range []net.Listener{grpcListener, httpListener} {
			if !listener.Addr().(*net.TCPAddr).IP.IsLoopback() {
				return errors.New("local deployment API requires loopback HTTP and gRPC listeners")
			}
		}
		agentv1.RegisterLocalDockerServiceServer(grpcServer, server.LocalDocker{DB: db, Authorize: authorize})
		address := os.Getenv("GRIDHELM_LOCAL_GATEWAY")
		if address != "" {
			gateway, err := litellm.New(address, os.Getenv("LITELLM_MASTER_KEY"))
			if err != nil {
				return err
			}
			gateway.ActivationTarget = db.ActivationTarget
			loop, stopLoop := context.WithCancel(ctx)
			done := make(chan struct{})
			go func() {
				defer close(done)
				ticker := time.NewTicker(time.Second)
				defer ticker.Stop()
				for {
					select {
					case <-loop.Done():
						return
					case <-ticker.C:
						if err := db.ReconcileRoute(loop, gateway); err != nil && loop.Err() == nil {
							log.Printf("local gateway reconciliation: %v", err)
						}
					}
				}
			}()
			defer func() { stopLoop(); <-done }()
		}
		handler = api.LocalHandler(db, address != "")
	}
	if dir := os.Getenv("GRIDHELM_PORTAL_DIR"); dir != "" {
		if os.Getenv("GRIDHELM_LOCAL_DOCKER") != "1" {
			return errors.New("the local portal requires GRIDHELM_LOCAL_DOCKER=1 and loopback control listeners")
		}
		mux := http.NewServeMux()
		mux.Handle("/", handler)
		mux.HandleFunc("GET /internal/metrics/nodes", api.NodeMetrics(db))
		mux.HandleFunc("GET /internal/metrics/targets", api.ScrapeTargets(db))
		resources := api.LocalResources(db, os.Getenv("GRIDHELM_LOCAL_GATEWAY") != "")
		cfg := api.PortalConfig{Origin: "http://" + httpListener.Addr().String(), ClientSecret: os.Getenv("GRIDHELM_PORTAL_CLIENT_SECRET")}
		if cfg.ClientSecret != "" || os.Getenv("GRIDHELM_PORTAL_OIDC") == "1" {
			cfg.Issuer = os.Getenv("GRIDHELM_OIDC_ISSUER")
			cfg.ClientID = os.Getenv("GRIDHELM_OIDC_AUDIENCE")
			if cfg.Issuer == "" || cfg.ClientSecret == "" {
				return errors.New("portal OIDC configuration incomplete")
			}
		}
		portal, err := api.NewPortal(startup, cfg, db, resources, projectHandler)
		if err != nil {
			return err
		}
		for _, pattern := range []string{"/portal/api/", "/portal/session", "/portal/login", "/portal/callback", "/portal/logout"} {
			mux.Handle(pattern, portal)
		}
		for path, file := range map[string]string{"/portal/{$}": "index.html", "/portal/main.js": "main.js", "/portal/main.css": "main.css", "/portal/assets/Barlow-SemiBold.ttf": "assets/Barlow-SemiBold.ttf", "/portal/OFL.txt": "OFL.txt", "/portal/MagicUI-LICENSE.txt": "MagicUI-LICENSE.txt"} {
			asset := filepath.Join(dir, file)
			info, err := os.Stat(asset)
			if err != nil || !info.Mode().IsRegular() {
				return errors.New("missing portal assets: run make portal and check GRIDHELM_PORTAL_DIR")
			}
			mux.HandleFunc("GET "+path, func(w http.ResponseWriter, r *http.Request) {
				w.Header().Set("X-Content-Type-Options", "nosniff")
				w.Header().Set("Content-Security-Policy", "default-src 'self'; style-src 'self' 'unsafe-inline'; img-src 'self' data:; frame-ancestors 'none'; object-src 'none'; base-uri 'none'")
				w.Header().Set("Cache-Control", "no-cache")
				http.ServeFile(w, r, asset)
			})
		}
		handler = mux
	}
	httpServer := &http.Server{
		Handler:           handler,
		ReadHeaderTimeout: 5 * time.Second,
		WriteTimeout:      10 * time.Second,
	}
	defer httpServer.Close()

	go func() { errs <- grpcServer.Serve(grpcListener) }()
	go func() { errs <- httpServer.Serve(httpListener) }()
	log.Printf("listening for HTTP on %s and gRPC on %s", httpListener.Addr(), grpcListener.Addr())
	select {
	case err := <-errs:
		return err
	case <-ctx.Done():
		shutdown, cancel := context.WithTimeout(context.Background(), 5*time.Second)
		defer cancel()
		grpcServer.Stop()
		return httpServer.Shutdown(shutdown)
	}
}
