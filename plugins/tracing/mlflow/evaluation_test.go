package mlflow

import (
	"encoding/json"
	"io"
	"net/http"
	"net/http/httptest"
	"strings"
	"testing"
	"time"
)

func TestEvaluationReconcilesLostArtifactAcknowledgement(t *testing.T) {
	e := Evaluation{
		TrainingRun: TrainingRun{
			JobID: "00000000-0000-0000-0000-000000000001", DatasetID: "00000000-0000-0000-0000-000000000002",
			Recipe: "qwen3-0.6b-cpu-lora-eval-v1", BaseRevision: strings.Repeat("1", 40), TrainSHA256: strings.Repeat("2", 64),
		},
		RunID: strings.Repeat("a", 32), AttemptID: "00000000-0000-0000-0000-000000000003",
		AdapterSHA256: strings.Repeat("3", 64), ConfigSHA256: strings.Repeat("4", 64),
		EvaluatedAt: time.Unix(100, 0),
		Summary: EvaluationSummary{
			TestSHA256: strings.Repeat("5", 64), ReportSHA256: strings.Repeat("6", 64),
			Samples: 2, CandidateExactMatches: 1, BaseMeanLatencyNS: 250_000, CandidateMeanLatencyNS: 125_000,
		},
	}
	record := run{}
	record.Info.ID, record.Info.Lifecycle = e.RunID, "active"
	path := "7/" + e.RunID + "/artifacts"
	record.Info.ArtifactURI = "mlflow-artifacts:/" + path
	record.Data.Tags = e.tags()
	artifactPath := "/api/2.0/mlflow-artifacts/artifacts/" + path + "/heldout/" + e.AttemptID + ".json"
	var artifact []byte
	var batches, uploads int
	service := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		switch {
		case r.Method == "GET" && r.URL.Path == "/api/2.0/mlflow/runs/get":
			if r.URL.Query().Get("run_id") != e.RunID {
				t.Error("requested a different run")
			}
			json.NewEncoder(w).Encode(map[string]any{"run": record})
		case r.Method == "POST" && r.URL.Path == "/api/2.0/mlflow/runs/log-batch":
			batches++
			var body struct {
				RunID   string   `json:"run_id"`
				Metrics []metric `json:"metrics"`
			}
			if json.NewDecoder(r.Body).Decode(&body) != nil || body.RunID != e.RunID || len(body.Metrics) != 6 {
				t.Error("unexpected metric batch", body)
			}
			record.Data.Metrics = body.Metrics
			io.WriteString(w, "{}")
		case r.Method == "GET" && r.URL.Path == artifactPath:
			if artifact == nil {
				http.NotFound(w, r)
			} else {
				w.Write(artifact)
			}
		case r.Method == "PUT" && r.URL.Path == artifactPath:
			uploads++
			artifact, _ = io.ReadAll(r.Body)
			http.Error(w, "write completed but acknowledgement lost", 502)
		default:
			t.Errorf("unexpected request %s %s", r.Method, r.URL)
			http.NotFound(w, r)
		}
	}))
	defer service.Close()
	c, err := New(service.URL, "7")
	if err != nil {
		t.Fatal(err)
	}
	if err := c.EnsureEvaluation(t.Context(), e); err == nil {
		t.Fatal("failed upload acknowledgement was treated as verified")
	}
	for range 2 {
		if err := c.EnsureEvaluation(t.Context(), e); err != nil {
			t.Fatal("readback of stored metrics and artifact failed", err)
		}
	}
	if batches != 1 || uploads != 1 || !strings.Contains(string(artifact), e.Summary.ReportSHA256) ||
		strings.Contains(string(artifact), `"rows"`) || !strings.Contains(string(artifact), `"promotable":false`) {
		t.Fatalf("unexpected tracking writes or artifact, batches=%d uploads=%d artifact=%s", batches, uploads, artifact)
	}
	e.Summary.ReportSHA256 = strings.Repeat("7", 64)
	if err := c.EnsureEvaluation(t.Context(), e); err == nil || uploads != 1 {
		t.Fatal("different evidence overwrote an existing tracking artifact", err)
	}
	e.Summary.ReportSHA256 = strings.Repeat("6", 64)
	record.Data.Metrics[0].Value = 9
	if err := c.EnsureEvaluation(t.Context(), e); err == nil || batches != 1 {
		t.Fatal("different evidence overwrote existing tracking metrics", err)
	}
	record.Info.ArtifactURI = "mlflow-artifacts:/8/" + e.RunID + "/artifacts"
	if err := c.EnsureEvaluation(t.Context(), e); err == nil || uploads != 1 {
		t.Fatal("evaluation accepted an artifact root in a different experiment", err)
	}
}
