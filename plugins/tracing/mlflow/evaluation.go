package mlflow

import (
	"bytes"
	"context"
	"encoding/json"
	"errors"
	"fmt"
	"io"
	"net/http"
	"net/url"
	"regexp"
	"time"
)

var sha256Digest = regexp.MustCompile(`^[0-9a-f]{64}$`)

type EvaluationSummary struct {
	TestSHA256             string `json:"test_sha256"`
	ReportSHA256           string `json:"report_sha256"`
	Samples                int32  `json:"samples"`
	BaseExactMatches       int32  `json:"base_exact_matches"`
	CandidateExactMatches  int32  `json:"candidate_exact_matches"`
	BaseMeanLatencyNS      int64  `json:"base_mean_latency_ns"`
	CandidateMeanLatencyNS int64  `json:"candidate_mean_latency_ns"`
	Promotable             bool   `json:"promotable"`
}

type Evaluation struct {
	TrainingRun
	RunID         string            `json:"run_id"`
	AttemptID     string            `json:"attempt_id"`
	AdapterSHA256 string            `json:"adapter_sha256"`
	ConfigSHA256  string            `json:"config_sha256"`
	EvaluatedAt   time.Time         `json:"evaluated_at"`
	Summary       EvaluationSummary `json:"summary"`
}

type metric struct {
	Key       string  `json:"key"`
	Value     float64 `json:"value"`
	Timestamp int64   `json:"timestamp"`
	Step      int64   `json:"step"`
}

func (e Evaluation) metrics() []metric {
	s := e.Summary
	var passed float64
	if s.Promotable {
		passed = 1
	}
	stamp := e.EvaluatedAt.UnixMilli()
	return []metric{
		{"heldout.samples", float64(s.Samples), stamp, 0},
		{"heldout.base_exact_matches", float64(s.BaseExactMatches), stamp, 0},
		{"heldout.candidate_exact_matches", float64(s.CandidateExactMatches), stamp, 0},
		{"heldout.base_mean_latency_ms", float64(s.BaseMeanLatencyNS) / 1e6, stamp, 0},
		{"heldout.candidate_mean_latency_ms", float64(s.CandidateMeanLatencyNS) / 1e6, stamp, 0},
		{"heldout.threshold_met", passed, stamp, 0},
	}
}

// EnsureEvaluation publishes only aggregates and provenance digests to the existing run.
func (c *Client) EnsureEvaluation(ctx context.Context, e Evaluation) error {
	if !runID.MatchString(e.RunID) || !jobID.MatchString(e.AttemptID) ||
		!sha256Digest.MatchString(e.AdapterSHA256) || !sha256Digest.MatchString(e.ConfigSHA256) ||
		!sha256Digest.MatchString(e.Summary.TestSHA256) || !sha256Digest.MatchString(e.Summary.ReportSHA256) {
		return errors.New("invalid MLflow evaluation provenance")
	}
	artifactRoot := c.experiment + "/" + e.RunID + "/artifacts"
	tracked, err := c.evaluationRun(ctx, e, artifactRoot)
	if err != nil {
		return err
	}
	expected := e.metrics()
	missing, err := missingMetrics(tracked.Data.Metrics, expected)
	if err != nil {
		return err
	}
	manifest, err := json.Marshal(struct {
		Version int    `json:"version"`
		Scorer  string `json:"scorer"`
		Evaluation
	}{1, "exact-match-strip-v1", e})
	if err != nil {
		return err
	}
	target := c.base.JoinPath("api/2.0/mlflow-artifacts/artifacts", artifactRoot, "heldout", e.AttemptID+".json")
	found, err := c.checkArtifact(ctx, target, manifest)
	if err != nil {
		return err
	}
	if len(missing) != 0 {
		var ack struct{}
		if err := c.post(ctx, "log-batch", map[string]any{"run_id": e.RunID, "metrics": missing}, &ack); err != nil {
			return err
		}
		tracked, err := c.evaluationRun(ctx, e, artifactRoot)
		if err != nil {
			return err
		}
		if missing, err := missingMetrics(tracked.Data.Metrics, expected); err != nil || len(missing) != 0 {
			return errors.Join(errors.New("MLflow evaluation metrics readback incomplete"), err)
		}
	}
	if !found {
		req, err := http.NewRequestWithContext(ctx, http.MethodPut, target.String(), bytes.NewReader(manifest))
		if err != nil {
			return err
		}
		req.Header.Set("Content-Type", "application/octet-stream")
		res, err := c.http.Do(req)
		if err != nil {
			return err
		}
		res.Body.Close()
		if res.StatusCode != http.StatusOK {
			return fmt.Errorf("MLflow evaluation artifact upload returned HTTP %d", res.StatusCode)
		}
		if found, err := c.checkArtifact(ctx, target, manifest); err != nil || !found {
			return errors.Join(errors.New("MLflow evaluation artifact readback incomplete"), err)
		}
	}
	return nil
}

func (c *Client) evaluationRun(ctx context.Context, e Evaluation, artifactRoot string) (run, error) {
	var result struct {
		Run run `json:"run"`
	}
	target := c.base.JoinPath("api/2.0/mlflow/runs/get")
	target.RawQuery = url.Values{"run_id": {e.RunID}}.Encode()
	req, err := http.NewRequestWithContext(ctx, http.MethodGet, target.String(), nil)
	if err != nil {
		return run{}, err
	}
	if err := c.readJSON(req, "get", &result); err != nil {
		return run{}, err
	}
	id, err := verifiedRun(result.Run, e.TrainingRun)
	if err != nil {
		return run{}, err
	}
	if id != e.RunID || result.Run.Info.ArtifactURI != "mlflow-artifacts:/"+artifactRoot {
		return run{}, errors.New("MLflow evaluation run must use its configured proxied artifact root")
	}
	return result.Run, nil
}

func missingMetrics(current, expected []metric) ([]metric, error) {
	var missing []metric
	for _, want := range expected {
		found := false
		for _, got := range current {
			if got.Key == want.Key {
				if found || got != want {
					return nil, errors.New("MLflow evaluation metrics conflict with verified results")
				}
				found = true
			}
		}
		if !found {
			missing = append(missing, want)
		}
	}
	return missing, nil
}

func (c *Client) checkArtifact(ctx context.Context, target *url.URL, expected []byte) (bool, error) {
	req, err := http.NewRequestWithContext(ctx, http.MethodGet, target.String(), nil)
	if err != nil {
		return false, err
	}
	res, err := c.http.Do(req)
	if err != nil {
		return false, err
	}
	defer res.Body.Close()
	switch res.StatusCode {
	case http.StatusNotFound:
		return false, nil
	case http.StatusOK:
		actual, err := io.ReadAll(io.LimitReader(res.Body, int64(len(expected)+1)))
		if err != nil {
			return false, err
		}
		if !bytes.Equal(actual, expected) {
			return false, errors.New("MLflow evaluation artifact conflicts with verified results")
		}
		return true, nil
	default:
		return false, fmt.Errorf("MLflow evaluation artifact read returned HTTP %d", res.StatusCode)
	}
}
