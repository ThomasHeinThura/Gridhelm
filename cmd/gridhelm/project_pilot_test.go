package main

import (
	"bytes"
	"crypto/rand"
	"encoding/hex"
	"encoding/json"
	"fmt"
	"github.com/ThomasHeinThura/gridhelm/internal/store"
	"net/http"
	"os"
	"os/exec"
	"strings"
	"testing"
	"time"
)

// This opt-in test uses two configured routes on the same dedicated MacBook engine.
func TestProjectKeyPilot(t *testing.T) {
	if os.Getenv("GRIDHELM_TEST_PROJECT_KEYS") != "1" {
		t.Skip("requires local project pilot")
	}
	t.Setenv("GRIDHELM_PROJECT_URL", "http://127.0.0.1:18090")
	manager := os.Getenv("GRIDHELM_OPERATOR_TOKEN")
	other := os.Getenv("GRIDHELM_TEST_OTHER_TOKEN")
	viewer := os.Getenv("GRIDHELM_TEST_VIEWER_TOKEN")
	if manager == "" || other == "" || viewer == "" {
		t.Fatal("three operator identities required")
	}
	var suffix [6]byte
	rand.Read(suffix[:])
	prefix := "pilot-" + hex.EncodeToString(suffix[:])
	runKey := func(token string, args ...string) ([]byte, error) {
		t.Helper()
		t.Setenv("GRIDHELM_OPERATOR_TOKEN", token)
		var out bytes.Buffer
		err := run(append([]string{"keys"}, args...), &out)
		return out.Bytes(), err
	}
	denied := func(token string, code int, args ...string) {
		t.Helper()
		_, err := runKey(token, args...)
		if err == nil || !strings.Contains(err.Error(), fmt.Sprintf("HTTP %d", code)) {
			t.Fatalf("expected %d for %s, got %v", code, args[0], err)
		}
	}
	issue := func(token, project, name, alias, ttl string) string {
		t.Helper()
		data, err := runKey(token, "issue", project, name, "--aliases", alias, "--ttl", ttl)
		if err != nil {
			t.Fatal(err)
		}
		t.Cleanup(func() {
			if _, err := runKey(token, "revoke", project, name); err != nil {
				t.Error(err)
			}
		})
		var k store.ProjectKey
		if json.Unmarshal(data, &k) != nil || k.State != "active" || k.Project != project || k.Secret == "" || len(k.Aliases) != 1 || k.Aliases[0] != alias {
			t.Fatal("unexpected issue receipt")
		}
		return k.Secret
	}
	const a = "project-alpha-chat"
	const b = "project-beta-chat"
	first := issue(manager, "alpha", prefix, a, "10m")
	rotated := issue(manager, "alpha", prefix+"-next", a, "10m")
	beta := issue(other, "beta", prefix, b, "10m")
	denied(manager, 409, "issue", "alpha", prefix, "--aliases", a)
	denied(other, 403, "revoke", "alpha", prefix)
	denied(other, 403, "list", "alpha")
	denied(manager, 403, "issue", "alpha", prefix+"-wide", "--aliases", a+","+b)
	denied(viewer, 403, "issue", "alpha", prefix+"-viewer", "--aliases", a)
	denied(viewer, 403, "revoke", "alpha", prefix)
	denied(first, 401, "list", "alpha")
	data, err := runKey(viewer, "list", "alpha")
	if err != nil || bytes.Contains(data, []byte(first)) || bytes.Contains(data, []byte(`"secret"`)) || !bytes.Contains(data, []byte(prefix)) {
		t.Fatal("viewer metadata", err)
	}
	engine := os.Getenv("GRIDHELM_TEST_ENGINE_ID")
	count := func() int {
		t.Helper()
		logs, err := exec.Command("docker", "--context", "orbstack", "logs", "gridhelm-"+engine).CombinedOutput()
		if err != nil {
			t.Fatal("engine logs", err)
		}
		return bytes.Count(logs, []byte(`"/v1/chat/completions"`)) + bytes.Count(logs, []byte(`"POST /v1/chat/completions HTTP/`))
	}
	before := count()
	chat := func(key, alias string, wantOK bool) {
		t.Helper()
		body, _ := json.Marshal(map[string]any{"model": alias, "messages": []map[string]string{{"role": "user", "content": "Say OK. /no_think"}}, "max_tokens": 48})
		req, _ := http.NewRequestWithContext(t.Context(), "POST", "http://127.0.0.1:14000/v1/chat/completions", bytes.NewReader(body))
		req.Header.Set("Content-Type", "application/json")
		req.Header.Set("Authorization", "Bearer "+key)
		response, err := (&http.Client{Timeout: 30 * time.Second}).Do(req)
		if err != nil {
			t.Fatal(err)
		}
		defer response.Body.Close()
		if wantOK {
			var result struct {
				Model   string
				Choices []struct{ Message struct{ Content string } }
			}
			if response.StatusCode != 200 || json.NewDecoder(response.Body).Decode(&result) != nil || result.Model != alias || len(result.Choices) != 1 || result.Choices[0].Message.Content == "" {
				t.Fatalf("inference failed, HTTP %d", response.StatusCode)
			}
		} else if response.StatusCode != 401 && response.StatusCode != 403 {
			t.Fatalf("expected denial, HTTP %d", response.StatusCode)
		}
	}
	chat(first, a, true)
	chat(first, b, false)
	chat(beta, b, true)
	chat(beta, a, false)
	chat(rotated, a, true)
	if _, err := runKey(manager, "revoke", "alpha", prefix); err != nil {
		t.Fatal(err)
	}
	chat(first, a, false)
	chat(rotated, a, true)
	chat(beta, b, true)
	short := issue(manager, "alpha", prefix+"-short", a, "2s")
	time.Sleep(3 * time.Second)
	chat(short, a, false)
	if count()-before != 5 {
		t.Fatal("upstream request count differs from five admitted requests")
	}
	t.Log("two projects, one viewer, rotation, expiry, and revocation verified; five requests reached the engine")
}
