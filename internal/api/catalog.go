package api

import (
	"context"
	"encoding/json"
	"errors"
	"io"
	"net/http"
	"net/url"
	"regexp"
	"strings"
	"time"

	"github.com/ThomasHeinThura/gridhelm/plugins/engine/vllm"
	"github.com/ThomasHeinThura/gridhelm/plugins/runtime/docker"
)

type catalogModel struct {
	ID       string        `json:"id"`
	Source   string        `json:"source"`
	Revision string        `json:"revision"`
	Task     string        `json:"task"`
	License  string        `json:"license,omitempty"`
	Profile  string        `json:"profile,omitempty"`
	Files    []catalogFile `json:"files,omitempty"`
}
type catalogFile struct {
	Name  string `json:"name"`
	Bytes int64  `json:"bytes"`
}
type catalogPage struct {
	Models []catalogModel `json:"models"`
	Next   string         `json:"next,omitempty"`
}

var modelID = regexp.MustCompile(`^[a-zA-Z0-9_-][a-zA-Z0-9_.-]{0,95}(/[a-zA-Z0-9_-][a-zA-Z0-9_.-]{0,95})?$`)
var modelCommit = regexp.MustCompile(`^[a-f0-9]{40}$`)

func curatedModels() ([]catalogModel, error) {
	hub := catalogModel{ID: "Qwen/Qwen3-0.6B", Source: "Hugging Face", Revision: vllm.Commit, Task: "text-generation", License: "apache-2.0", Profile: vllm.Profile}
	for _, a := range vllm.Artifacts {
		hub.Files = append(hub.Files, catalogFile{a.Name, a.Size})
	}
	ollama := catalogModel{ID: docker.Profile, Source: "Ollama", Revision: docker.Manifest, Task: "text-generation", License: "apache-2.0", Profile: docker.Profile}
	blobs, err := docker.ModelBlobs()
	if err != nil {
		return nil, err
	}
	for _, blob := range blobs {
		ollama.Files = append(ollama.Files, catalogFile{blob.Digest, blob.Size})
	}
	return []catalogModel{hub, ollama}, nil
}

func hubJSON(ctx context.Context, path string, params url.Values, out any) (string, error) {
	req, err := http.NewRequestWithContext(ctx, "GET", "https://huggingface.co/api/models"+path+"?"+params.Encode(), nil)
	if err != nil {
		return "", err
	}
	resp, err := toolClient.Do(req)
	if err != nil {
		return "", err
	}
	defer resp.Body.Close()
	if resp.StatusCode != http.StatusOK {
		return "", errors.New("Hub unavailable")
	}
	const limit = 2 << 20
	b, err := io.ReadAll(io.LimitReader(resp.Body, limit+1))
	if err != nil || len(b) > limit || json.Unmarshal(b, out) != nil {
		return "", errors.New("invalid Hub response")
	}
	link, _, ok := strings.Cut(resp.Header.Get("Link"), ">; rel=\"next\"")
	if ok {
		u, err := url.Parse(strings.TrimPrefix(link, "<"))
		if err == nil && len(u.Query().Get("cursor")) <= 4096 {
			return u.Query().Get("cursor"), nil
		}
	}
	return "", nil
}

func catalog(w http.ResponseWriter, r *http.Request) {
	q := r.URL.Query()
	models, err := curatedModels()
	if err != nil {
		http.Error(w, "invalid curated manifest", 500)
		return
	}
	if q.Get("source") == "" || q.Get("source") == "curated" {
		toolJSON(w, catalogPage{Models: models})
		return
	}
	if q.Get("source") != "hub" || len(q.Get("q")) > 128 || len(q.Get("cursor")) > 4096 || len(q.Get("task")) > 80 {
		http.Error(w, "invalid catalog query", 400)
		return
	}
	params := url.Values{"limit": {"12"}, "expand": {"sha", "tags", "pipeline_tag"}, "search": {q.Get("q")}}
	if task := q.Get("task"); task != "" {
		params.Set("pipeline_tag", task)
	}
	if cursor := q.Get("cursor"); cursor != "" {
		params.Set("cursor", cursor)
	}
	var rows []struct {
		ID, Sha  string
		Pipeline string `json:"pipeline_tag"`
		Tags     []string
	}
	ctx, cancel := context.WithTimeout(r.Context(), 8*time.Second)
	defer cancel()
	next, err := hubJSON(ctx, "", params, &rows)
	if err != nil {
		http.Error(w, "Hugging Face search unavailable", 503)
		return
	}
	page := catalogPage{Models: []catalogModel{}, Next: next}
	for _, row := range rows {
		if !modelID.MatchString(row.ID) || !modelCommit.MatchString(row.Sha) {
			continue
		}
		m := catalogModel{ID: row.ID, Source: "Hugging Face", Revision: row.Sha, Task: row.Pipeline}
		for _, tag := range row.Tags {
			if val, ok := strings.CutPrefix(tag, "license:"); ok {
				m.License = val
				break
			}
		}
		if row.ID == "Qwen/Qwen3-0.6B" && row.Sha == vllm.Commit {
			m = models[0]
		}
		page.Models = append(page.Models, m)
	}
	toolJSON(w, page)
}

func catalogFiles(w http.ResponseWriter, r *http.Request) {
	q := r.URL.Query()
	id, rev := q.Get("id"), q.Get("revision")
	if !modelID.MatchString(id) || !modelCommit.MatchString(rev) || len(q.Get("cursor")) > 4096 {
		http.Error(w, "invalid model revision", 400)
		return
	}
	params := url.Values{"recursive": {"true"}, "limit": {"50"}}
	if cursor := q.Get("cursor"); cursor != "" {
		params.Set("cursor", cursor)
	}
	var rows []struct {
		Type, Path string
		Size       int64
	}
	ctx, cancel := context.WithTimeout(r.Context(), 8*time.Second)
	defer cancel()
	next, err := hubJSON(ctx, "/"+id+"/tree/"+rev, params, &rows)
	if err != nil {
		http.Error(w, "Hugging Face file list unavailable", 503)
		return
	}
	files := []catalogFile{}
	for _, row := range rows {
		if row.Type == "file" && row.Size >= 0 && row.Path != "" {
			files = append(files, catalogFile{row.Path, row.Size})
		}
	}
	toolJSON(w, map[string]any{"files": files, "next": next})
}
