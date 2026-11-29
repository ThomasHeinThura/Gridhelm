package agent

import (
	"context"
	"encoding/json"
	"errors"
	"fmt"
	"io"
	"net/http"
	"net/url"
	"strings"
	"time"

	agentv1 "github.com/ThomasHeinThura/gridhelm/proto/agent/v1"
)

// The operator supplies a trusted local model server, never an inference prompt.
func modelsURL(base string) (string, error) {
	if base == "" {
		return "", nil
	}
	u, err := url.Parse(base)
	if err != nil || (u.Scheme != "http" && u.Scheme != "https") || u.Hostname() == "" || u.User != nil || u.RawQuery != "" || u.Fragment != "" {
		return "", errors.New("invalid model server base URL")
	}
	return u.JoinPath("v1/models").String(), nil
}

func discoverModels(ctx context.Context, endpoint string) (*agentv1.ExternalModels, error) {
	client := http.Client{Timeout: 2 * time.Second, CheckRedirect: func(*http.Request, []*http.Request) error { return http.ErrUseLastResponse }}
	req, err := http.NewRequestWithContext(ctx, http.MethodGet, endpoint, nil)
	if err != nil {
		return nil, err
	}
	resp, err := client.Do(req)
	if err != nil {
		return nil, err
	}
	defer resp.Body.Close()
	if resp.StatusCode != http.StatusOK {
		return nil, fmt.Errorf("model list returned HTTP %d", resp.StatusCode)
	}
	const maxBody = 1 << 20
	body, err := io.ReadAll(io.LimitReader(resp.Body, maxBody+1))
	if err != nil {
		return nil, err
	}
	var list struct {
		Data []struct {
			ID string `json:"id"`
		} `json:"data"`
	}
	if len(body) > maxBody || json.Unmarshal(body, &list) != nil || list.Data == nil || len(list.Data) > 256 {
		return nil, errors.New("invalid model list")
	}
	models := &agentv1.ExternalModels{}
	for _, m := range list.Data {
		if strings.TrimSpace(m.ID) == "" || len(m.ID) > 512 || strings.ContainsRune(m.ID, 0) {
			return nil, errors.New("invalid model ID")
		}
		models.Ids = append(models.Ids, m.ID)
	}
	return models, nil
}
