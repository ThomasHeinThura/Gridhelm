// Package mlflow tracks Gridhelm training jobs through the MLflow REST API.
package mlflow

import (
	"bytes"
	"context"
	"encoding/json"
	"errors"
	"fmt"
	"io"
	"net"
	"net/http"
	"net/url"
	"regexp"
	"time"
)

var (
	experimentID = regexp.MustCompile(`^[0-9]+$`)
	jobID        = regexp.MustCompile(`^[0-9a-f]{8}(-[0-9a-f]{4}){3}-[0-9a-f]{12}$`)
	runID        = regexp.MustCompile(`^[0-9a-f]{32}$`)
)

const jobTag = "gridhelm.job_id"

type Client struct {
	base       *url.URL
	experiment string
	http       http.Client
}

type TrainingRun struct {
	JobID        string    `json:"job_id"`
	DatasetID    string    `json:"dataset_id"`
	Recipe       string    `json:"recipe"`
	BaseRevision string    `json:"base_revision"`
	TrainSHA256  string    `json:"train_sha256"`
	CreatedAt    time.Time `json:"-"`
}

type tag struct {
	Key   string `json:"key"`
	Value string `json:"value"`
}

type run struct {
	Info struct {
		ID          string `json:"run_id"`
		Lifecycle   string `json:"lifecycle_stage"`
		ArtifactURI string `json:"artifact_uri"`
	} `json:"info"`
	Data struct {
		Tags    []tag    `json:"tags"`
		Metrics []metric `json:"metrics"`
	} `json:"data"`
}

func New(address, experiment string) (*Client, error) {
	base, err := url.Parse(address)
	if err != nil || base.Scheme != "http" || !net.ParseIP(base.Hostname()).IsLoopback() ||
		base.User != nil || base.RawQuery != "" || base.Fragment != "" || !experimentID.MatchString(experiment) {
		return nil, errors.New("configure a loopback MLflow URL and training experiment number")
	}
	return &Client{base: base, experiment: experiment, http: http.Client{
		Timeout:       4 * time.Second,
		CheckRedirect: func(*http.Request, []*http.Request) error { return http.ErrUseLastResponse },
	}}, nil
}

func (t TrainingRun) tags() []tag {
	return []tag{{jobTag, t.JobID}, {"gridhelm.dataset_id", t.DatasetID},
		{"gridhelm.recipe", t.Recipe}, {"gridhelm.base_revision", t.BaseRevision}, {"gridhelm.train_sha256", t.TrainSHA256}}
}

func verifiedRun(r run, expected TrainingRun) (string, error) {
	if !runID.MatchString(r.Info.ID) || r.Info.Lifecycle != "active" {
		return "", errors.New("MLflow returned an invalid or deleted training run")
	}
	if !tagsMatch(r.Data.Tags, expected.tags()) {
		return "", errors.New("MLflow run provenance does not match the training job")
	}
	return r.Info.ID, nil
}

func (c *Client) Find(ctx context.Context, job TrainingRun) (string, error) {
	if !jobID.MatchString(job.JobID) {
		return "", errors.New("invalid training job ID")
	}
	var result struct {
		Runs []run  `json:"runs"`
		Next string `json:"next_page_token"`
	}
	err := c.post(ctx, "runs/search", map[string]any{
		"experiment_ids": []string{c.experiment},
		"filter":         "tags.`" + jobTag + "` = '" + job.JobID + "'",
		"run_view_type":  "ALL",
		"max_results":    2,
	}, &result)
	if err != nil {
		return "", err
	}
	if len(result.Runs) > 1 || result.Next != "" {
		return "", errors.New("multiple MLflow runs match the training job")
	}
	if len(result.Runs) == 0 {
		return "", nil
	}
	return verifiedRun(result.Runs[0], job)
}

func (c *Client) Create(ctx context.Context, job TrainingRun) (string, error) {
	var result struct {
		Run run `json:"run"`
	}
	err := c.post(ctx, "runs/create", map[string]any{
		"experiment_id": c.experiment, "start_time": job.CreatedAt.UnixMilli(),
		"run_name": "Gridhelm CPU LoRA " + job.JobID, "tags": job.tags(),
	}, &result)
	if err != nil {
		return "", err
	}
	return verifiedRun(result.Run, job)
}

func (c *Client) post(ctx context.Context, action string, body any, result any) error {
	content, err := json.Marshal(body)
	if err != nil {
		return err
	}
	req, err := http.NewRequestWithContext(ctx, http.MethodPost, c.base.JoinPath("api/2.0/mlflow", action).String(), bytes.NewReader(content))
	if err != nil {
		return err
	}
	req.Header.Set("Content-Type", "application/json")
	return c.readJSON(req, action, result)
}

func (c *Client) get(ctx context.Context, action string, query url.Values, result any) error {
	target := c.base.JoinPath("api/2.0/mlflow", action)
	target.RawQuery = query.Encode()
	req, err := http.NewRequestWithContext(ctx, http.MethodGet, target.String(), nil)
	if err != nil {
		return err
	}
	return c.readJSON(req, action, result)
}

type apiStatusError struct {
	action string
	code   int
}

func (e *apiStatusError) Error() string {
	return fmt.Sprintf("MLflow %s returned HTTP %d", e.action, e.code)
}

func (c *Client) readJSON(req *http.Request, action string, result any) error {
	res, err := c.http.Do(req)
	if err != nil {
		return err
	}
	defer res.Body.Close()
	if res.StatusCode != http.StatusOK {
		return &apiStatusError{action, res.StatusCode}
	}
	return json.NewDecoder(io.LimitReader(res.Body, 128<<10)).Decode(result)
}
