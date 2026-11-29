package main

import (
	"bytes"
	"encoding/json"
	"net/http"
	"net/http/httptest"
	"strings"
	"testing"
)

func TestNodes(t *testing.T) {
	server := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		if r.Method != "GET" || r.URL.Path != "/v1/nodes" {
			t.Errorf("unexpected request: %s %s", r.Method, r.URL.Path)
			w.WriteHeader(http.StatusNotFound)
			return
		}
		w.Write([]byte(`[{"name":"node-1","last_seen":"2026-11-29T10:00:00Z","status":"online","gpu_count":0}]`))
	}))
	defer server.Close()

	var output bytes.Buffer
	if err := run([]string{"nodes", "--server", server.URL}, &output); err != nil {
		t.Fatal(err)
	}
	for _, want := range []string{"LAST SEEN (UTC)", "node-1", "2026-11-29T10:00:00Z", "online"} {
		if !strings.Contains(output.String(), want) {
			t.Fatalf("output %q missing %q", output.String(), want)
		}
	}
	output.Reset()
	if err := run([]string{"nodes", "--server", server.URL, "--json"}, &output); err != nil {
		t.Fatal(err)
	}
	var inventory []struct {
		GPUCount *int `json:"gpu_count"`
	}
	if err := json.Unmarshal(output.Bytes(), &inventory); err != nil || len(inventory) != 1 || inventory[0].GPUCount == nil || *inventory[0].GPUCount != 0 {
		t.Fatalf("missing zero GPU count in JSON: %s", output.String())
	}

}
