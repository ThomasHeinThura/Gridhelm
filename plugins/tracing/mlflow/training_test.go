package mlflow

import (
	"encoding/json"
	"net/http"
	"net/http/httptest"
	"strings"
	"testing"
)

func TestTrainingRunSearchRequiresUniqueProvenance(t *testing.T) {
	job := TrainingRun{JobID: "00000000-0000-0000-0000-000000000001", DatasetID: "dataset", Recipe: "fixture", BaseRevision: "base", TrainSHA256: "digest"}
	id := strings.Repeat("1", 32)
	direct := run{}
	direct.Info.ID, direct.Info.Lifecycle = id, "active"
	direct.Data.Tags = job.tags()
	wrong := direct
	wrong.Data.Tags = job.tags()
	wrong.Data.Tags[1].Value = "different"
	for _, trial := range []struct {
		name string
		runs []run
		want string
	}{
		{"unique", []run{direct}, id},
		{"duplicate", []run{direct, direct}, ""},
		{"wrong provenance", []run{wrong}, ""},
	} {
		t.Run(trial.name, func(t *testing.T) {
			s := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
				var body struct {
					Filter string `json:"filter"`
					View   string `json:"run_view_type"`
				}
				if r.Method != "POST" || r.URL.Path != "/api/2.0/mlflow/runs/search" ||
					json.NewDecoder(r.Body).Decode(&body) != nil ||
					body.Filter != "tags.`gridhelm.job_id` = '"+job.JobID+"'" || body.View != "ALL" {
					t.Error("incorrect MLflow search")
					http.Error(w, "invalid fixture request", 400)
					return
				}
				json.NewEncoder(w).Encode(map[string]any{"runs": trial.runs})
			}))
			defer s.Close()
			c, err := New(s.URL, "0")
			if err != nil {
				t.Fatal(err)
			}
			got, err := c.Find(t.Context(), job)
			if got != trial.want || (err == nil) != (trial.want != "") {
				t.Fatal(got, err)
			}
		})
	}
}

func TestTrainingTrackingRequiresLoopback(t *testing.T) {
	for _, endpoint := range []string{"http://example.invalid", "http://127.0.0.1/?redirect=1", "http://user@127.0.0.1"} {
		if _, err := New(endpoint, "0"); err == nil {
			t.Fatal("accepted endpoint", endpoint)
		}
	}
}
