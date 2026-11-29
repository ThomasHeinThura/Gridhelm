package api

import (
	"context"
	"encoding/json"
	"net/http"
	"net/http/httptest"
	"strings"
	"testing"
	"time"

	"github.com/ThomasHeinThura/gridhelm/internal/store"
)

func TestLocalToolOrigin(t *testing.T) {
	for _, raw := range []string{"https://external.invalid", "http://other.invalid", "http://user@localhost", "http://localhost/proxy", "http://127.0.0.1?target=elsewhere"} {
		if _, ok := localURL(raw); ok {
			t.Fatalf("accepted %s", raw)
		}
	}
}
func TestBenchmarkEndpoint(t *testing.T) {
	base := "http://127.0.0.1:33000"
	path := "/deployments/abc"
	if !benchmarkEndpoint(base, "always-on", "abc") || !benchmarkEndpoint(base+path, "on-demand", "abc") {
		t.Fatal("local benchmark endpoint rejected")
	}
	for _, raw := range []string{base, base + "/deployments/other", base + "/nested" + path, "http://remote.invalid:80" + path} {
		if benchmarkEndpoint(raw, "on-demand", "abc") {
			t.Fatalf("accepted %s", raw)
		}
	}
}

func TestBenchmarkFailuresAndThresholds(t *testing.T) {
	s := stage{Offered: 2, Seconds: 2, Samples: []sample{{OK: true, FirstMS: 200, Output: 10}, {OK: false}}}
	summarize(&s)
	if s.Eligible || s.Throughput != 5 || s.Achieved != .5 {
		t.Fatal(s)
	}
	s = stage{Offered: 1, Seconds: 2, Samples: []sample{{OK: true, FirstMS: 50, Output: 6}, {OK: true, FirstMS: 3000, Output: 6}}}
	summarize(&s)
	if !s.Eligible || s.P95 != 3000 {
		t.Fatal(s)
	}
}
func TestPortalOriginAndSession(t *testing.T) {
	backend := http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) { w.WriteHeader(202) })
	h, err := NewPortal(context.Background(), PortalConfig{}, store.Store{}, backend, nil)
	if err != nil {
		t.Fatal(err)
	}
	for _, tc := range []struct {
		origin, header string
		want           int
	}{{"", "1", 403}, {"http://evil.invalid", "1", 403}, {"http://localhost", "", 403}, {"http://localhost", "1", 202}} {
		r := httptest.NewRequest("POST", "http://localhost/portal/api/v1/placement", nil)
		r.Header.Set("Origin", tc.origin)
		r.Header.Set("X-Gridhelm-Portal", tc.header)
		w := httptest.NewRecorder()
		h.ServeHTTP(w, r)
		if w.Code != tc.want {
			t.Errorf("origin %q got %d", tc.origin, w.Code)
		}
	}
	p := portal{sessions: map[string]portalSession{}}
	id := p.save(portalSession{Subject: "test", Expires: time.Now().Add(time.Minute)})
	if p.lookup(id, true).Subject != "test" || p.lookup(id, false).Subject != "" {
		t.Fatal("session replay")
	}
}
func TestExplorerPaths(t *testing.T) {
	var spec struct {
		Paths map[string]map[string]struct{ Summary string }
	}
	if err := json.Unmarshal(openAPI, &spec); err != nil {
		t.Fatal(err)
	}
	mux := LocalResources(store.Store{}, true).(*http.ServeMux)
	for path, methods := range spec.Paths {
		for method, op := range methods {
			if !strings.HasPrefix(path, "/v1/projects") {
				route := strings.NewReplacer("{node}", "worker", "{name}", "model", "{alias}", "chat", "{deployment}", "model", "{service}", "MLflow").Replace(path)
				_, pattern := mux.Handler(httptest.NewRequest(strings.ToUpper(method), route, nil))
				if pattern == "/" && path != NodesPath || pattern == "" {
					t.Fatalf("unmounted operation %s %s", method, path)
				}
			}
			if !strings.HasPrefix(path, "/v1/") || op.Summary == "" || method != strings.ToLower(method) {
				t.Fatal(path, method)
			}
		}
	}
}
