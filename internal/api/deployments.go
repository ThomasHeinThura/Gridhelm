package api

import (
	"encoding/json"
	"errors"
	"io"
	"net"
	"net/http"
	"os"

	"github.com/ThomasHeinThura/gridhelm/internal/store"
	"github.com/ThomasHeinThura/gridhelm/plugins/engine/vllm"
	"github.com/ThomasHeinThura/gridhelm/plugins/runtime/docker"
	"github.com/jackc/pgx/v5"
)

func LocalHandler(db store.Store, gatewayEnabled bool) http.Handler {
	resources := LocalResources(db, gatewayEnabled)
	return http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		if !loopbackHost(r.Host) || r.Header.Get("Origin") != "" || r.Header.Get("Authorization") != "" || r.Header.Get("Sec-Fetch-Site") != "" {
			http.Error(w, "local CLI access required", 403)
			return
		}
		resources.ServeHTTP(w, r)
	})
}

func loopbackHost(authority string) bool {
	host, _, err := net.SplitHostPort(authority)
	if err != nil {
		host = authority
	}
	return host == "localhost" || net.ParseIP(host).IsLoopback()
}

// LocalResources is mounted behind either the CLI guard or the portal session guard.
func LocalResources(db store.Store, gatewayEnabled bool) http.Handler {
	mux := http.NewServeMux()
	mux.Handle("/", Handler(db))
	mux.HandleFunc("GET /v1/catalog", catalog)
	mux.HandleFunc("GET /v1/catalog/files", catalogFiles)
	downloadEndpoints(mux, db)
	mux.HandleFunc("POST /v1/deployments/{name}/activation", func(w http.ResponseWriter, r *http.Request) {
		d, err := db.Activate(r.Context(), r.PathValue("name"), "", "", 0)
		if err != nil {
			http.Error(w, "eligible on-demand deployment required", 409)
			return
		}
		toolJSON(w, d)
	})
	mux.HandleFunc("GET /v1/integrations", integrations(db))
	mux.HandleFunc("POST /v1/integrations/{service}/verify", integrations(db))
	mux.HandleFunc("POST /v1/playground", playground(os.Getenv("GRIDHELM_LOCAL_GATEWAY")))
	mux.HandleFunc("GET /v1/deployments/{name}/benchmarks", benchmarks(db))
	mux.HandleFunc("POST /v1/deployments/{name}/benchmarks", benchmarks(db))
	mux.HandleFunc("GET /v1/openapi.json", explorer)
	mux.HandleFunc("GET /v1/deployments/{name}/metrics", MetricHandler(db, os.Getenv("GRIDHELM_PROMETHEUS_URL")))
	mux.HandleFunc("GET /v1/profiles", func(w http.ResponseWriter, r *http.Request) {
		type profile struct {
			Name     string `json:"name"`
			Engine   string `json:"engine"`
			Revision string `json:"revision"`
			Memory   int64  `json:"memory_mib"`
			Disk     int64  `json:"disk_mib"`
		}
		w.Header().Set("Content-Type", "application/json")
		json.NewEncoder(w).Encode([]profile{{vllm.Profile, "vLLM CPU", vllm.Revision, vllm.MemoryMin / docker.MiB, docker.DiskMin / docker.MiB}, {docker.Profile, "Ollama CPU", docker.Revision, docker.MemoryMin / docker.MiB, docker.DiskMin / docker.MiB}})
	})
	handle := func(w http.ResponseWriter, r *http.Request) {
		var err error
		var d any
		ctx := r.Context()
		if node := r.PathValue("node"); node != "" {
			if r.Pattern == "GET /v1/nodes/{node}/routes" {
				d, err = db.NodeRoutes(ctx, node)
			} else {
				d, err = db.ActiveDeployments(ctx, node)
			}
		} else if r.Pattern == "GET /v1/deployments/{name}/events" {
			d, err = db.DeploymentEvents(ctx, r.PathValue("name"))
		} else if alias := r.PathValue("alias"); alias != "" {
			switch r.Method {
			case "PUT":
				if r.Pattern == "PUT /v1/publications/{alias}/deployments/{deployment}" {
					d, err = db.Publish(ctx, alias, r.PathValue("deployment"))
				} else {
					d, err = db.Stage(ctx, alias, r.PathValue("deployment"))
				}
			case "DELETE":
				d, err = db.Retire(ctx, alias)
			case "GET":
				d, err = db.Route(ctx, alias)
			}
		} else {
			switch r.Method {
			case "POST":
				if r.Header.Get("Content-Type") != "application/json" {
					http.Error(w, "expected application/json", 415)
					return
				}
				var spec store.DeployRequest
				dec := json.NewDecoder(http.MaxBytesReader(w, r.Body, 8192))
				dec.DisallowUnknownFields()
				if dec.Decode(&spec) != nil || dec.Decode(&struct{}{}) != io.EOF {
					http.Error(w, "invalid deployment request", 400)
					return
				}
				d, err = db.Place(ctx, spec, r.URL.Path == "/v1/placement")
			case "DELETE":
				d, err = db.Stop(ctx, r.PathValue("name"))
			case "GET":
				d, err = db.Status(ctx, r.PathValue("name"))
			}
		}
		if err != nil {
			switch {
			case errors.Is(err, pgx.ErrNoRows):
				http.Error(w, "resource not found", 404)
			case errors.Is(err, docker.ErrCapacity), errors.Is(err, store.ErrConflict):
				http.Error(w, err.Error(), 409)
			default:
				http.Error(w, "store unavailable", 503)
			}
			return
		}
		w.Header().Set("Content-Type", "application/json")
		if err := json.NewEncoder(w).Encode(d); err != nil {
			return
		}
	}
	for _, path := range []string{"GET /v1/deployments/{name}/events", "GET /v1/nodes/{node}/routes", "GET /v1/nodes/{node}/deployments", "POST /v1/placement", "POST /v1/deployments", "GET /v1/deployments/{name}", "DELETE /v1/deployments/{name}"} {
		mux.HandleFunc(path, handle)
	}
	if gatewayEnabled {
		for _, path := range []string{"PUT /v1/publications/{alias}/deployments/{deployment}", "PUT /v1/routes/{alias}/deployments/{deployment}", "GET /v1/routes/{alias}", "DELETE /v1/routes/{alias}"} {
			mux.HandleFunc(path, handle)
		}
	}
	return mux
}
