package mlflow

import (
	"context"
	"errors"
	"net/http"
	"net/url"
	"regexp"

	"github.com/ThomasHeinThura/gridhelm/internal/dataset"
)

var registryVersion = regexp.MustCompile(`^[1-9][0-9]*$`)

type CandidateRef struct {
	Name    string `json:"name"`
	Version string `json:"version"`
}

type candidateVersion struct {
	CandidateRef
	RunID  string `json:"run_id"`
	Source string `json:"source"`
	Status string `json:"status"`
	Tags   []tag  `json:"tags"`
}

func CandidateName(jobID string) string { return "gridhelm-" + jobID }

func (c *Client) EnsureCandidate(ctx context.Context, e Evaluation, files dataset.AdapterFiles, claim func() (bool, error)) (CandidateRef, error) {
	s := e.Summary
	if !s.Promotable || s.Samples != 2 || s.CandidateExactMatches != 2 ||
		s.BaseExactMatches < 0 || s.BaseExactMatches >= s.CandidateExactMatches ||
		!jobID.MatchString(e.JobID) || !runID.MatchString(e.RunID) || !jobID.MatchString(e.AttemptID) ||
		!sha256Digest.MatchString(s.TestSHA256) || !sha256Digest.MatchString(s.ReportSHA256) ||
		!files.Verify(e.ConfigSHA256, e.AdapterSHA256) {
		return CandidateRef{}, errors.New("candidate requires a passing evaluation and verified adapter files")
	}
	root := c.experiment + "/" + e.RunID + "/artifacts"
	if _, err := c.evaluationRun(ctx, e, root); err != nil {
		return CandidateRef{}, err
	}
	artifactPath := root + "/adapters/" + e.AttemptID
	for _, item := range []struct {
		name string
		data []byte
	}{{dataset.AdapterConfigName, files.Config}, {dataset.AdapterWeightsName, files.Weights}} {
		target := c.base.JoinPath("api/2.0/mlflow-artifacts/artifacts", artifactPath, item.name)
		found, err := c.checkArtifact(ctx, target, item.data)
		if err != nil {
			return CandidateRef{}, err
		}
		if !found {
			if err := c.writeArtifact(ctx, target, item.data); err != nil {
				return CandidateRef{}, err
			}
		}
	}
	name := CandidateName(e.JobID)
	if err := c.ensureRegisteredModel(ctx, name, e.JobID); err != nil {
		return CandidateRef{}, err
	}
	tags := append(e.tags(), tag{"gridhelm.attempt_id", e.AttemptID},
		tag{"gridhelm.config_sha256", e.ConfigSHA256}, tag{"gridhelm.adapter_sha256", e.AdapterSHA256},
		tag{"gridhelm.test_sha256", s.TestSHA256}, tag{"gridhelm.report_sha256", s.ReportSHA256})
	source := "mlflow-artifacts:/" + artifactPath
	result, err := c.findVersion(ctx, name, e.RunID, source, tags)
	if err != nil || result.Version != "" {
		return result, err
	}
	ok, err := claim()
	if err != nil || !ok {
		return CandidateRef{}, err
	}
	var ack struct{}
	if err := c.post(ctx, "model-versions/create", map[string]any{
		"name": name, "source": source, "run_id": e.RunID, "tags": tags,
	}, &ack); err != nil {
		return CandidateRef{}, err
	}
	return c.findVersion(ctx, name, e.RunID, source, tags)
}

func (c *Client) ensureRegisteredModel(ctx context.Context, name, job string) error {
	var result struct {
		Model struct {
			Name string `json:"name"`
			Tags []tag  `json:"tags"`
		} `json:"registered_model"`
	}
	query := url.Values{"name": {name}}
	err := c.get(ctx, "registered-models/get", query, &result)
	var statusErr *apiStatusError
	if errors.As(err, &statusErr) && statusErr.code == http.StatusNotFound {
		var ack struct{}
		if err := c.post(ctx, "registered-models/create", map[string]any{
			"name": name, "tags": []tag{{jobTag, job}},
		}, &ack); err != nil {
			return err
		}
		err = c.get(ctx, "registered-models/get", query, &result)
	}
	if err != nil {
		return err
	}
	if result.Model.Name != name || !tagsMatch(result.Model.Tags, []tag{{jobTag, job}}) {
		return errors.New("MLflow registered model has different ownership")
	}
	return nil
}

func (c *Client) findVersion(ctx context.Context, name, run, source string, tags []tag) (CandidateRef, error) {
	var result struct {
		Versions []candidateVersion `json:"model_versions"`
		Next     string             `json:"next_page_token"`
	}
	if err := c.get(ctx, "model-versions/search", url.Values{
		"filter": {"name = '" + name + "'"}, "max_results": {"2"},
	}, &result); err != nil {
		return CandidateRef{}, err
	}
	if len(result.Versions) > 1 || result.Next != "" {
		return CandidateRef{}, errors.New("multiple MLflow model versions match the training job")
	}
	if len(result.Versions) == 0 {
		return CandidateRef{}, nil
	}
	v := result.Versions[0]
	if v.Name != name || !registryVersion.MatchString(v.Version) || v.RunID != run || v.Source != source ||
		!tagsMatch(v.Tags, tags) {
		return CandidateRef{}, errors.New("MLflow version provenance does not match the verified candidate")
	}
	if v.Status != "READY" {
		return CandidateRef{}, errors.New("MLflow model version is not ready")
	}
	return v.CandidateRef, nil
}

func tagsMatch(current, expected []tag) bool {
	values := make(map[string]string, len(current))
	for _, item := range current {
		if _, exists := values[item.Key]; exists {
			return false
		}
		values[item.Key] = item.Value
	}
	for _, item := range expected {
		if value, found := values[item.Key]; !found || value != item.Value {
			return false
		}
	}
	return true
}
