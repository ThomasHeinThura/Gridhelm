package api

import (
	"bufio"
	"bytes"
	"context"
	"crypto/rand"
	"encoding/hex"
	"encoding/json"
	"io"
	"net/http"
	"net/url"
	"os"
	"regexp"
	"strings"
	"time"

	"github.com/ThomasHeinThura/gridhelm/internal/store"
)

// All local tool clients pin their origin and refuse provider redirects.
func localURL(raw string) (*url.URL, bool) {
	u, err := url.Parse(raw)
	return u, err == nil && u.Scheme == "http" && loopbackHost(u.Host) && u.User == nil && u.RawQuery == "" && u.Fragment == "" && (u.Path == "" || u.Path == "/")
}

var toolClient = &http.Client{Timeout: 45 * time.Second, CheckRedirect: func(*http.Request, []*http.Request) error { return http.ErrUseLastResponse }}

func toolJSON(w http.ResponseWriter, v any) {
	w.Header().Set("Content-Type", "application/json")
	json.NewEncoder(w).Encode(v)
}

func playground(base string) http.HandlerFunc {
	return func(w http.ResponseWriter, r *http.Request) {
		u, ok := localURL(base)
		if !ok {
			http.Error(w, "gateway unavailable", 503)
			return
		}
		var in struct{ Alias, Prompt string }
		dec := json.NewDecoder(http.MaxBytesReader(w, r.Body, 8192))
		dec.DisallowUnknownFields()
		k := r.Header.Get("X-Gridhelm-Inference-Key")
		if dec.Decode(&in) != nil || dec.Decode(&struct{}{}) != io.EOF || !store.DeploymentName.MatchString(in.Alias) || strings.TrimSpace(in.Prompt) == "" || k == "" || len(k) > 512 || k == os.Getenv("LITELLM_MASTER_KEY") {
			http.Error(w, "provide an alias, prompt and inference key", 400)
			return
		}
		payload, _ := json.Marshal(map[string]any{"model": in.Alias, "messages": []map[string]string{{"role": "user", "content": in.Prompt}}, "max_tokens": 128, "stream": true, "stream_options": map[string]bool{"include_usage": true}})
		req, _ := http.NewRequestWithContext(r.Context(), "POST", u.JoinPath("v1/chat/completions").String(), bytes.NewReader(payload))
		req.Header.Set("Content-Type", "application/json")
		req.Header.Set("Authorization", "Bearer "+k)
		var ids [24]byte
		rand.Read(ids[:])
		trace := hex.EncodeToString(ids[:16])
		req.Header.Set("traceparent", "00-"+trace+"-"+hex.EncodeToString(ids[16:])+"-01")
		resp, err := toolClient.Do(req)
		if err != nil {
			http.Error(w, "gateway unavailable", 502)
			return
		}
		defer resp.Body.Close()
		if resp.StatusCode != 200 {
			http.Error(w, "gateway rejected the request", resp.StatusCode)
			return
		}
		w.Header().Set("X-Gridhelm-Trace", trace)
		w.Header().Set("Content-Type", "text/event-stream")
		w.Header().Set("Cache-Control", "no-store")
		ctl := http.NewResponseController(w)
		ctl.SetWriteDeadline(time.Now().Add(45 * time.Second))
		scan := bufio.NewScanner(io.LimitReader(resp.Body, 2<<20))
		for scan.Scan() {
			if _, err := io.WriteString(w, scan.Text()+"\n"); err != nil {
				return
			}
			if scan.Text() == "" {
				if err := ctl.Flush(); err != nil {
					return
				}
			}
		}
	}
}

type toolSpec struct{ service, env, path, capability string }

var toolSpecs = []toolSpec{{"LiteLLM", "GRIDHELM_LOCAL_GATEWAY", "model/info", "authenticated route inventory"}, {"MLflow", "GRIDHELM_MLFLOW_URL", "api/2.0/mlflow/experiments/search", "experiment search"}, {"Prometheus", "GRIDHELM_PROMETHEUS_URL", "api/v1/status/buildinfo", "query service build information"}}

type integration struct {
	Version    string     `json:"version,omitempty"`
	Service    string     `json:"service"`
	Endpoint   string     `json:"endpoint,omitempty"`
	Capability string     `json:"capability"`
	Verified   *time.Time `json:"verified_at,omitempty"`
}

var toolVersion = regexp.MustCompile(`^[0-9]+(\.[0-9]+){1,3}([-+.][a-zA-Z0-9.-]+)?$`)

func installedVersion(ctx context.Context, u *url.URL, service string) (string, bool) {
	path := map[string]string{"LiteLLM": "openapi.json", "MLflow": "version", "Prometheus": "api/v1/status/buildinfo"}[service]
	req, _ := http.NewRequestWithContext(ctx, "GET", u.JoinPath(path).String(), nil)
	resp, err := toolClient.Do(req)
	if err != nil {
		return "", false
	}
	defer resp.Body.Close()
	if resp.StatusCode != 200 {
		return "", false
	}
	var version string
	if service == "MLflow" {
		body, err := io.ReadAll(io.LimitReader(resp.Body, 80))
		if err != nil {
			return "", false
		}
		version = strings.TrimSpace(string(body))
	} else {
		var meta struct{ Data, Info struct{ Version string } }
		if json.NewDecoder(io.LimitReader(resp.Body, 8<<20)).Decode(&meta) != nil {
			return "", false
		}
		if service == "LiteLLM" {
			version = meta.Info.Version
		} else {
			version = meta.Data.Version
		}
	}
	return version, len(version) <= 64 && toolVersion.MatchString(version)
}

func integrations(db store.Store) http.HandlerFunc {
	return func(w http.ResponseWriter, r *http.Request) {
		list := []integration{}
		for _, s := range toolSpecs {
			if r.Method == "POST" && r.PathValue("service") != s.service {
				continue
			}
			u, ok := localURL(os.Getenv(s.env))
			item := integration{Service: s.service, Capability: s.capability}
			if ok {
				item.Endpoint = u.String()
			}
			if r.Method == "POST" {
				if !ok {
					http.Error(w, "configure the local endpoint first", 409)
					return
				}
				ctx, cancel := context.WithTimeout(r.Context(), 3*time.Second)
				defer cancel()
				method := "GET"
				var body io.Reader
				if s.service == "MLflow" {
					method = "POST"
					body = strings.NewReader(`{"max_results":1}`)
				}
				req, _ := http.NewRequestWithContext(ctx, method, u.JoinPath(s.path).String(), body)
				if s.service == "LiteLLM" {
					req.Header.Set("Authorization", "Bearer "+os.Getenv("LITELLM_MASTER_KEY"))
				}
				if body != nil {
					req.Header.Set("Content-Type", "application/json")
				}
				resp, err := toolClient.Do(req)
				if err != nil {
					http.Error(w, "connectivity check failed", 502)
					return
				}
				defer resp.Body.Close()
				var envelope map[string]json.RawMessage
				key := map[string]string{"LiteLLM": "data", "Prometheus": "data", "MLflow": "experiments"}[s.service]
				if resp.StatusCode != 200 || json.NewDecoder(io.LimitReader(resp.Body, 4<<20)).Decode(&envelope) != nil || envelope[key] == nil {
					http.Error(w, "capability check failed", 502)
					return
				}
				version, valid := installedVersion(ctx, u, s.service)
				if !valid {
					http.Error(w, "unable to verify installed version", 502)
					return
				}
				if expected := r.URL.Query().Get("version"); expected != "" && expected != version {
					http.Error(w, "installed version does not match requested version", 409)
					return
				}
				item.Version = version
				var stamp time.Time
				err = db.Pool.QueryRow(r.Context(), "INSERT INTO integration_checks(service,endpoint,capability,version) VALUES($1,$2,$3,$4) ON CONFLICT(service) DO UPDATE SET endpoint=excluded.endpoint,capability=excluded.capability,version=excluded.version,verified_at=now() RETURNING verified_at", s.service, item.Endpoint, s.capability, version).Scan(&stamp)
				if err != nil {
					http.Error(w, "registration unavailable", 503)
					return
				}
				item.Verified = &stamp
				toolJSON(w, item)
				return
			}
			err := db.Pool.QueryRow(r.Context(), "SELECT max(verified_at),coalesce(max(version),'') FROM integration_checks WHERE service=$1 AND endpoint=$2", s.service, item.Endpoint).Scan(&item.Verified, &item.Version)
			if err != nil {
				http.Error(w, "registrations unavailable", 503)
				return
			}
			list = append(list, item)
		}
		if r.Method == "POST" {
			http.NotFound(w, r)
			return
		}
		toolJSON(w, list)
	}
}
