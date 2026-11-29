package litellm

import (
	"context"
	"errors"
	"fmt"
	"slices"
	"strings"
	"time"
)

type keyInfo struct {
	Alias    string    `json:"key_alias"`
	Type     string    `json:"key_type"`
	Models   []string  `json:"models"`
	Expires  time.Time `json:"expires"`
	Metadata struct {
		Project string `json:"gridhelm_project"`
	} `json:"metadata"`
}

func (c *Client) findKey(ctx context.Context, id, project string) (*keyInfo, error) {
	if !idPattern.MatchString(id) || !aliasPattern.MatchString(project) {
		return nil, errors.New("invalid key identity")
	}
	alias := "gridhelm-" + id
	var list struct {
		Keys  []keyInfo
		Count *int `json:"total_count"`
	}
	if err := c.call(ctx, "GET", "/key/list?return_full_object=true&key_alias="+alias, nil, &list); err != nil {
		return nil, err
	}
	if list.Keys == nil || list.Count == nil || *list.Count != len(list.Keys) {
		return nil, errors.New("incomplete key inventory")
	}
	if len(list.Keys) == 0 {
		return nil, nil
	}
	if len(list.Keys) != 1 || list.Keys[0].Alias != alias || list.Keys[0].Metadata.Project != project {
		return nil, errors.New("gateway key ownership mismatch")
	}
	return &list.Keys[0], nil
}

func (c *Client) Issue(ctx context.Context, id, project string, aliases []string, ttl int) (string, time.Time, error) {
	var zero time.Time
	if !idPattern.MatchString(id) || !aliasPattern.MatchString(project) || len(aliases) == 0 || ttl < 1 {
		return "", zero, errors.New("invalid key scope")
	}
	for _, alias := range aliases {
		if !aliasPattern.MatchString(alias) {
			return "", zero, errors.New("invalid model alias")
		}
	}
	var issued struct{ Key string }
	spec := map[string]any{"key_alias": "gridhelm-" + id, "key_type": "llm_api", "models": aliases, "metadata": map[string]string{"gridhelm_project": project}, "duration": fmt.Sprintf("%ds", ttl)}
	started := time.Now()
	if err := c.call(ctx, "POST", "/key/generate", spec, &issued); err != nil {
		return "", zero, err
	}
	info, err := c.findKey(ctx, id, project)
	if err != nil {
		return "", zero, err
	}
	if info == nil || info.Type != "llm_api" || !strings.HasPrefix(issued.Key, "sk-") || !info.Expires.After(started) || info.Expires.After(time.Now().Add(time.Duration(ttl+1)*time.Second)) {
		return "", zero, errors.New("gateway key constraints differ from request")
	}
	slices.Sort(info.Models)
	if !slices.Equal(info.Models, aliases) {
		return "", zero, errors.New("gateway key model scope differs from request")
	}
	return issued.Key, info.Expires, nil
}
func (c *Client) Revoke(ctx context.Context, id, project string) error {
	info, err := c.findKey(ctx, id, project)
	if err != nil || info == nil {
		return err
	}
	if err := c.call(ctx, "POST", "/key/delete", map[string]any{"key_aliases": []string{info.Alias}}, nil); err != nil {
		return err
	}
	info, err = c.findKey(ctx, id, project)
	if err == nil && info != nil {
		return errors.New("gateway key removal pending")
	}
	return err
}

// Probe uses a short-lived inference-only key and checks the client-visible alias.
func (c *Client) Probe(ctx context.Context, alias string) error {
	if !aliasPattern.MatchString(alias) {
		return errors.New("invalid probe alias")
	}
	var key struct{ Key string }
	if err := c.call(ctx, "POST", "/key/generate", map[string]any{"models": []string{alias}, "key_type": "llm_api", "duration": "60s"}, &key); err != nil {
		return err
	}
	if !strings.HasPrefix(key.Key, "sk-") {
		return errors.New("invalid probe key")
	}
	client := *c
	client.key = key.Key
	var response struct {
		Model   string
		Choices []struct{ Message struct{ Content string } }
	}
	err := client.call(ctx, "POST", "/v1/chat/completions", map[string]any{"model": alias, "messages": []map[string]string{{"role": "user", "content": "Reply OK. /no_think"}}, "max_tokens": 48, "temperature": 0}, &response)
	cleanup, cancel := context.WithTimeout(context.WithoutCancel(ctx), 3*time.Second)
	defer cancel()
	revokeErr := c.call(cleanup, "POST", "/key/delete", map[string]any{"keys": []string{key.Key}}, nil)
	if err != nil {
		return err
	}
	if revokeErr != nil {
		return revokeErr
	}
	if response.Model != alias || len(response.Choices) != 1 || response.Choices[0].Message.Content == "" {
		return errors.New("inference probe did not return the route alias and a completion")
	}
	return nil
}
