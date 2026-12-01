package mlflow

import (
	"crypto/sha256"
	"encoding/json"
	"fmt"
	"io"
	"net/http"
	"net/http/httptest"
	"strings"
	"testing"

	"github.com/ThomasHeinThura/gridhelm/internal/dataset"
)

func TestCandidateReconcilesLostVersionResponse(t *testing.T) {
	digest := func(data []byte) string { return fmt.Sprintf("%x", sha256.Sum256(data)) }
	files := dataset.AdapterFiles{Config: []byte("config"), Weights: []byte("weights")}
	e := Evaluation{
		TrainingRun: TrainingRun{JobID: "00000000-0000-0000-0000-000000000001", DatasetID: "00000000-0000-0000-0000-000000000002",
			Recipe: "qwen3-0.6b-cpu-lora-eval-v1", BaseRevision: strings.Repeat("1", 40), TrainSHA256: strings.Repeat("2", 64)},
		RunID: strings.Repeat("a", 32), AttemptID: "00000000-0000-0000-0000-000000000003",
		ConfigSHA256: digest(files.Config), AdapterSHA256: digest(files.Weights),
		Summary: EvaluationSummary{
			TestSHA256: strings.Repeat("3", 64), ReportSHA256: strings.Repeat("4", 64),
			Samples: 2, CandidateExactMatches: 2, BaseMeanLatencyNS: 2, CandidateMeanLatencyNS: 1, Promotable: true,
		},
	}
	name := CandidateName(e.JobID)
	root := "9/" + e.RunID + "/artifacts"
	artifactPath := "/api/2.0/mlflow-artifacts/artifacts/" + root + "/adapters/" + e.AttemptID + "/"
	source := "mlflow-artifacts:/" + root + "/adapters/" + e.AttemptID
	tracked := run{}
	tracked.Info.ID, tracked.Info.Lifecycle, tracked.Info.ArtifactURI = e.RunID, "active", "mlflow-artifacts:/"+root
	tracked.Data.Tags = e.tags()
	var registered bool
	var versions []candidateVersion
	var writes, claims int
	artifacts := make(map[string][]byte)
	s := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		const base = "/api/2.0/mlflow/"
		switch {
		case r.Method == "GET" && r.URL.Path == base+"runs/get":
			json.NewEncoder(w).Encode(map[string]any{"run": tracked})
		case r.Method == "GET" && strings.HasPrefix(r.URL.Path, artifactPath):
			if data, ok := artifacts[r.URL.Path]; ok {
				w.Write(data)
			} else {
				http.NotFound(w, r)
			}
		case r.Method == "PUT" && strings.HasPrefix(r.URL.Path, artifactPath):
			artifacts[r.URL.Path], _ = io.ReadAll(r.Body)
			io.WriteString(w, "{}")
		case r.Method == "GET" && r.URL.Path == base+"registered-models/get":
			if !registered {
				http.NotFound(w, r)
				return
			}
			json.NewEncoder(w).Encode(map[string]any{"registered_model": map[string]any{"name": name, "tags": []tag{{jobTag, e.JobID}}}})
		case r.Method == "POST" && r.URL.Path == base+"registered-models/create":
			registered = true
			io.WriteString(w, "{}")
		case r.Method == "GET" && r.URL.Path == base+"model-versions/search":
			if r.URL.Query().Get("filter") != "name = '"+name+"'" {
				t.Error("unscoped registry lookup")
			}
			json.NewEncoder(w).Encode(map[string]any{"model_versions": versions})
		case r.Method == "POST" && r.URL.Path == base+"model-versions/create":
			writes++
			var requested candidateVersion
			if err := json.NewDecoder(r.Body).Decode(&requested); err != nil || requested.Name != name ||
				requested.RunID != e.RunID || requested.Source != source || len(artifacts) != 2 ||
				string(artifacts[artifactPath+dataset.AdapterWeightsName]) != string(files.Weights) {
				t.Error("created a registry version without the correct provenance and files", err)
			}
			requested.Version, requested.Status = "1", "READY"
			versions = []candidateVersion{requested}
			http.Error(w, "write completed but acknowledgement was lost", 502)
		default:
			t.Errorf("unexpected request %s %s", r.Method, r.URL)
			http.NotFound(w, r)
		}
	}))
	defer s.Close()
	c, err := New(s.URL, "9")
	if err != nil {
		t.Fatal(err)
	}
	claim := func() (bool, error) { claims++; return claims == 1, nil }
	if _, err := c.EnsureCandidate(t.Context(), e, files, claim); err == nil {
		t.Fatal("accepted a failed create acknowledgement")
	}
	for range 2 {
		result, err := c.EnsureCandidate(t.Context(), e, files, claim)
		if err != nil || result.Name != name || result.Version != "1" {
			t.Fatal("failed to reconcile exact model version", result, err)
		}
	}
	if writes != 1 || claims != 1 {
		t.Fatalf("version creation replayed, writes=%d claims=%d", writes, claims)
	}
	versions[0].Source = source + "-different"
	if _, err := c.EnsureCandidate(t.Context(), e, files, claim); err == nil {
		t.Fatal("version with different artifact source accepted")
	}
	versions[0].Source = source
	artifacts[artifactPath+dataset.AdapterWeightsName] = []byte("altered")
	if _, err := c.EnsureCandidate(t.Context(), e, files, claim); err == nil {
		t.Fatal("candidate bound to changed artifact bytes")
	}
	artifacts[artifactPath+dataset.AdapterWeightsName] = files.Weights
	versions = append(versions, versions[0])
	if _, err := c.EnsureCandidate(t.Context(), e, files, claim); err == nil {
		t.Fatal("duplicate versions accepted")
	}
	e.Summary.Promotable = false
	if _, err := c.EnsureCandidate(t.Context(), e, files, claim); err == nil {
		t.Fatal("failed threshold accepted")
	}
}
