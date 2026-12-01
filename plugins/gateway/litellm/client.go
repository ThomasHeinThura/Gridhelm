// Package litellm manages routes in the single-writer laptop gateway pilot.
package litellm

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

	"github.com/ThomasHeinThura/gridhelm/plugins/engine/vllm"
)

type Client struct {
	base, key        string
	http             *http.Client
	ActivationTarget func(context.Context, string) (string, string, error)
}

var idPattern = regexp.MustCompile(`^[0-9a-f]{8}(-[0-9a-f]{4}){3}-[0-9a-f]{12}$`)
var aliasPattern = regexp.MustCompile(`^[a-z][a-z0-9-]{0,62}$`)

func New(address, key string) (*Client, error) {
	u, err := url.Parse(address)
	if err != nil || u.Scheme != "http" || !net.ParseIP(u.Hostname()).IsLoopback() || u.Port() == "" || u.User != nil || u.RawQuery != "" || u.Fragment != "" || u.Path != "" || key == "" {
		return nil, errors.New("a loopback gateway origin and management key are required")
	}
	return &Client{base: address, key: key, http: &http.Client{Timeout: 15 * time.Second, CheckRedirect: func(*http.Request, []*http.Request) error { return http.ErrUseLastResponse }}}, nil
}

func (c *Client) call(ctx context.Context, method, path string, payload, result any) error {
	var body io.Reader
	if payload != nil {
		b, err := json.Marshal(payload)
		if err != nil {
			return err
		}
		body = bytes.NewReader(b)
	}
	req, err := http.NewRequestWithContext(ctx, method, c.base+path, body)
	if err != nil {
		return err
	}
	req.Header.Set("Authorization", "Bearer "+c.key)
	req.Header.Set("Content-Type", "application/json")
	resp, err := c.http.Do(req)
	if err != nil {
		return err
	}
	defer resp.Body.Close()
	if resp.StatusCode < 200 || resp.StatusCode >= 300 {
		return fmt.Errorf("gateway %s %s returned HTTP %d", method, path, resp.StatusCode)
	}
	if result != nil {
		return json.NewDecoder(io.LimitReader(resp.Body, 8<<20)).Decode(result)
	}
	return nil
}

type model struct {
	Alias  string `json:"model_name"`
	Params struct {
		Model string `json:"model"`
		Base  string `json:"api_base"`
	} `json:"litellm_params"`
	Info struct {
		ID string `json:"id"`
	} `json:"model_info"`
}

func (c *Client) observe(ctx context.Context, id, alias string, exclusiveAlias bool) (*model, error) {
	if !idPattern.MatchString(id) || !aliasPattern.MatchString(alias) {
		return nil, errors.New("invalid gateway route identity")
	}
	var list struct {
		Data []model `json:"data"`
	}
	if err := c.call(ctx, "GET", "/model/info", nil, &list); err != nil {
		return nil, err
	}
	if list.Data == nil {
		return nil, errors.New("invalid gateway inventory")
	}
	var owned *model
	for i, m := range list.Data {
		if m.Info.ID == id && m.Alias == alias {
			owned = &list.Data[i]
			continue
		}
		if m.Info.ID == id || (exclusiveAlias && m.Alias == alias) {
			return nil, errors.New("gateway route identity conflict")
		}
	}
	return owned, nil
}

var activationPath = regexp.MustCompile(`/deployments/([a-f0-9-]{36})/v1$`)

func upstreamModel(modelName, base string) string {
	if match := activationPath.FindStringSubmatch(base); len(match) == 2 {
		return modelName + "@" + match[1]
	}
	return modelName
}
func (m *model) matches(modelName, base string) bool {
	return m != nil && m.Params.Model == "openai/"+upstreamModel(modelName, base) && m.Params.Base == base
}

func engineBase(id string) string { return "http://gridhelm-" + id + ":11434/v1" }

func (c *Client) target(ctx context.Context, id string) (string, string, error) {
	if c.ActivationTarget != nil {
		base, key, err := c.ActivationTarget(ctx, id)
		if err != nil || base != "" {
			return base, key, err
		}
	}
	return engineBase(id), "local-engine", nil
}

func (c *Client) Matches(ctx context.Context, id, alias, deploymentID, modelName string) (bool, error) {
	m, err := c.observe(ctx, id, alias, true)
	if err != nil {
		return false, err
	}
	base, _, err := c.target(ctx, deploymentID)
	return m.matches(modelName, base), err
}

// Apply uses the caller's persisted provider ID for retries and ownership checks.
func (c *Client) Apply(ctx context.Context, id, alias, deploymentID, modelName string) error {
	if !idPattern.MatchString(deploymentID) || (modelName != "qwen3:0.6b" && modelName != vllm.AdapterModel) {
		return errors.New("unsupported local upstream")
	}
	current, err := c.observe(ctx, id, alias, true)
	if err != nil {
		return err
	}
	base, key, err := c.target(ctx, deploymentID)
	if err != nil {
		return err
	}
	target := "openai/" + upstreamModel(modelName, base)
	if current.matches(modelName, base) {
		return nil
	}
	params := map[string]string{"model": target, "api_base": base, "api_key": key}
	if current == nil {
		err = c.call(ctx, "POST", "/model/new", map[string]any{"model_name": alias, "model_info": map[string]string{"id": id}, "litellm_params": params}, nil)
	} else {
		err = c.call(ctx, "PATCH", "/model/"+id+"/update", map[string]any{"litellm_params": params}, nil)
	}
	if err != nil {
		return err
	}
	current, err = c.observe(ctx, id, alias, true)
	if err != nil {
		return err
	}
	if !current.matches(modelName, base) {
		return errors.New("gateway readback pending")
	}
	return nil
}

func (c *Client) Remove(ctx context.Context, id, alias string) error {
	current, err := c.observe(ctx, id, alias, false)
	if err != nil || current == nil {
		return err
	}
	if err = c.call(ctx, "POST", "/model/delete", map[string]string{"id": id}, nil); err != nil {
		return err
	}
	current, err = c.observe(ctx, id, alias, false)
	if err == nil && current != nil {
		return errors.New("gateway removal pending")
	}
	return err
}
