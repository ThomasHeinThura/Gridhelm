package store

import (
	"encoding/json"
	"net/http"
	"net/http/httptest"
	"strings"
	"sync"
	"testing"

	"github.com/ThomasHeinThura/gridhelm/plugins/tracing/mlflow"
	pb "github.com/ThomasHeinThura/gridhelm/proto/agent/v1"
)

func TestTrainingTrackingReconcilesLostCreate(t *testing.T) {
	db, ctx := testStore(t)
	if err := db.Migrate(ctx); err != nil {
		t.Fatal(err)
	}
	if _, err := db.Pool.Exec(ctx, `INSERT INTO projects(name) VALUES ('alpha');
		INSERT INTO project_memberships(project,issuer,subject,role) VALUES ('alpha','issuer','manager','manager')`); err != nil {
		t.Fatal(err)
	}
	if err := db.RecordHeartbeat(ctx, &pb.Heartbeat{NodeName: "worker", AgentVersion: "fixture", MemoryTotalBytes: 1}); err != nil {
		t.Fatal(err)
	}
	if _, err := db.SyncDocker(ctx, &pb.WorkerSample{Node: "worker"}); err != nil {
		t.Fatal(err)
	}
	dataset := trainingDataset(t, db, ctx, "alpha", "tracked", 4)
	actor := Actor{"issuer", "manager"}
	job, err := db.QueueTraining(ctx, "alpha", actor, TrainingRequest{DatasetID: dataset, Recipe: CPUTrainingRecipe, Key: "track"})
	if err != nil {
		t.Fatal(err)
	}

	id := strings.Repeat("a", 32)
	var mu sync.Mutex
	var attempts int
	var found bool
	var tags json.RawMessage
	api := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		mu.Lock()
		defer mu.Unlock()
		switch r.URL.Path {
		case "/api/2.0/mlflow/runs/create":
			var result struct {
				Tags json.RawMessage `json:"tags"`
			}
			if err := json.NewDecoder(r.Body).Decode(&result); err != nil {
				t.Error(err)
			}
			tags = result.Tags
			attempts++
			http.Error(w, "lost create result", 503)
		case "/api/2.0/mlflow/runs/search":
			runs := []any{}
			if found {
				runs = append(runs, map[string]any{
					"info": map[string]string{"run_id": id, "lifecycle_stage": "active"},
					"data": map[string]any{"tags": tags},
				})
			}
			json.NewEncoder(w).Encode(map[string]any{"runs": runs})
		default:
			http.NotFound(w, r)
		}
	}))
	defer api.Close()
	client, err := mlflow.New(api.URL, "0")
	if err != nil {
		t.Fatal(err)
	}
	if err := db.ReconcileTrainingRun(ctx, client); err != nil {
		t.Fatal("queued job should not call tracking", err)
	}
	if _, err := db.Pool.Exec(ctx, `INSERT INTO training_attempts(job_id,node,reserved_memory_bytes,reserved_disk_bytes)
		VALUES($1,'worker',1,1)`, job.ID); err != nil {
		t.Fatal(err)
	}
	if err := db.ReconcileTrainingRun(ctx, client); err == nil {
		t.Fatal("lost create should surface failure")
	}
	for range 2 {
		if err := db.ReconcileTrainingRun(ctx, client); err != nil {
			t.Fatal(err)
		}
	}
	mu.Lock()
	found = true
	mu.Unlock()
	if err := db.ReconcileTrainingRun(ctx, client); err != nil {
		t.Fatal(err)
	}
	got, err := db.TrainingJob(ctx, "alpha", actor, job.ID)
	if err != nil || got.MLflowRunID != id {
		t.Fatal("missing recovered MLflow identity", got, err)
	}
	mu.Lock()
	defer mu.Unlock()
	if attempts != 1 {
		t.Fatalf("MLflow received %d creates for one job", attempts)
	}
}
