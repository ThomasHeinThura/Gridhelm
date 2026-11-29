package litellm

import (
	"context"
	"encoding/json"
	"net/http"
	"net/http/httptest"
	"testing"
	"time"
)

func TestForeignAliasCannotBeChangedOrRemoved(t *testing.T) {
	const id = "11111111-1111-4111-8111-111111111111"
	s := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		if r.Method != "GET" || r.URL.Path != "/model/info" || r.Header.Get("Authorization") != "Bearer private" {
			t.Errorf("unexpected management call %s %s", r.Method, r.URL.Path)
		}
		w.Write([]byte(`{"data":[{"model_name":"shared","model_info":{"id":"foreign"}}]}`))
	}))
	defer s.Close()
	c, err := New(s.URL, "private")
	if err != nil {
		t.Fatal(err)
	}
	if c.Apply(context.Background(), id, "shared", id, "qwen3:0.6b") == nil || c.Remove(context.Background(), id, "shared") != nil {
		t.Fatal("accepted foreign alias")
	}
}

func TestIssueRejectsWiderScopeAndRevokeChecksOwnership(t *testing.T) {
	const id = "11111111-1111-4111-8111-111111111111"
	gateway := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		switch r.URL.Path {
		case "/key/generate":
			json.NewEncoder(w).Encode(map[string]string{"key": "sk-test"})
		case "/key/list":
			info := keyInfo{Alias: "gridhelm-" + id, Type: "llm_api", Models: []string{"private", "extra"}, Expires: time.Now().Add(25 * time.Second)}
			info.Metadata.Project = "alpha"
			json.NewEncoder(w).Encode(map[string]any{"keys": []keyInfo{info}, "total_count": 1})
		default:
			t.Error("unexpected mutation", r.URL.Path)
			w.WriteHeader(http.StatusBadRequest)
		}
	}))
	defer gateway.Close()
	c, err := New(gateway.URL, "test")
	if err != nil {
		t.Fatal(err)
	}
	secret, _, err := c.Issue(t.Context(), id, "alpha", []string{"private"}, 30)
	if err == nil || secret != "" {
		t.Fatal("returned a secret with broader upstream privileges")
	}
	if err := c.Revoke(t.Context(), id, "beta"); err == nil {
		t.Fatal("accepted a foreign provider key")
	}
}

func TestOnDemandModelIdentity(t *testing.T) {
	id := "12345678-1234-4234-8234-123456789abc"
	base := "http://worker:11435/deployments/" + id + "/v1"
	if upstreamModel("qwen3:0.6b", base) != "qwen3:0.6b@"+id {
		t.Fatal("missing deployment identity")
	}
	m := &model{}
	m.Params.Model = "openai/qwen3:0.6b@" + id
	m.Params.Base = base
	if !m.matches("qwen3:0.6b", base) {
		t.Fatal("proxy route does not match")
	}
	if upstreamModel("qwen3:0.6b", "http://gridhelm-"+id+":11434/v1") != "qwen3:0.6b" {
		t.Fatal("always-on model changed")
	}
}
