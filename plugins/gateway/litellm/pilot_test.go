package litellm

import (
	"bytes"
	"context"
	"crypto/rand"
	"encoding/hex"
	"encoding/json"
	"fmt"
	"io"
	"net/http"
	"os"
	"os/exec"
	"strings"
	"testing"
	"time"
)

// TestLaptopGateway runs only against the disposable MacBook Compose gateway.
func TestLaptopGateway(t *testing.T) {
	deployment := os.Getenv("GRIDHELM_M2_TEST_DEPLOYMENT_ID")
	if deployment == "" {
		t.Skip("set GRIDHELM_M2_TEST_DEPLOYMENT_ID for the local gateway pilot")
	}
	ctx := t.Context()
	c, err := New("http://127.0.0.1:14000", os.Getenv("LITELLM_MASTER_KEY"))
	if err != nil {
		t.Fatal(err)
	}
	token := make([]byte, 16)
	if _, err := rand.Read(token); err != nil {
		t.Fatal(err)
	}
	trace := hex.EncodeToString(token)
	id := fmt.Sprintf("%s-%s-4%s-8%s-%s", trace[:8], trace[8:12], trace[13:16], trace[17:20], trace[20:])
	alias := "pilot-" + trace[:12]
	retry := func(action func() error) {
		t.Helper()
		until := time.Now().Add(45 * time.Second)
		for {
			err := action()
			if err == nil {
				return
			}
			if time.Now().After(until) {
				t.Fatal(err)
			}
			time.Sleep(time.Second)
		}
	}
	t.Cleanup(func() {
		if err := c.Remove(context.Background(), id, alias); err != nil {
			t.Errorf("cleanup route: %v", err)
		}
	})
	apply := func() error { return c.Apply(ctx, id, alias, deployment, "qwen3:0.6b") }
	retry(apply)
	retry(apply)
	standby := os.Getenv("GRIDHELM_M2_TEST_STANDBY_ID")
	rpm := 2
	if standby != "" {
		rpm += 2
	}
	upstreamCount := func(id string) int {
		t.Helper()
		if !idPattern.MatchString(id) {
			t.Fatal("invalid pilot deployment ID")
		}
		logs, err := exec.Command("docker", "--context", "orbstack", "logs", "gridhelm-"+id).CombinedOutput()
		if err != nil {
			t.Fatal("cannot inspect laptop engine logs", err)
		}
		return bytes.Count(logs, []byte(`"/v1/chat/completions"`)) + bytes.Count(logs, []byte(`"POST /v1/chat/completions HTTP/`))
	}
	start := upstreamCount(deployment)
	standbyStart := 0
	if standby != "" {
		standbyStart = upstreamCount(standby)
	}
	var issued struct{ Key string }
	if err := c.call(ctx, "POST", "/key/generate", map[string]any{"models": []string{alias}, "duration": "10m", "rpm_limit": rpm}, &issued); err != nil || issued.Key == "" {
		t.Fatal("issue scoped key", err)
	}
	key := issued.Key
	revoke := func() error {
		return c.call(context.Background(), "POST", "/key/delete", map[string]any{"keys": []string{key}}, nil)
	}
	cleanup := true
	t.Cleanup(func() {
		if cleanup {
			if err := revoke(); err != nil {
				t.Errorf("cleanup key: %v", err)
			}
		}
	})
	send := func(key, model string, stream bool, tools bool) (int, []byte) {
		t.Helper()
		body := map[string]any{"model": model, "messages": []map[string]string{{"role": "user", "content": "Call lookup for Oslo. /no_think Gridhelm-canary-" + trace}}, "max_tokens": 96, "temperature": 0, "stream": stream}
		if tools {
			body["tools"] = []any{map[string]any{"type": "function", "function": map[string]any{"name": "lookup", "description": "Look up a city", "parameters": map[string]any{"type": "object", "properties": map[string]any{"city": map[string]string{"type": "string"}}, "required": []string{"city"}}}}}
		}
		b, err := json.Marshal(body)
		if err != nil {
			t.Fatal(err)
		}
		req, err := http.NewRequestWithContext(ctx, "POST", c.base+"/v1/chat/completions", bytes.NewReader(b))
		if err != nil {
			t.Fatal(err)
		}
		if key != "" {
			req.Header.Set("Authorization", "Bearer "+key)
		}
		req.Header.Set("Content-Type", "application/json")
		if stream {
			req.Header.Set("traceparent", "00-"+trace+"-1111111111111111-01")
		}
		resp, err := (&http.Client{Timeout: 90 * time.Second}).Do(req)
		if err != nil {
			t.Fatal(err)
		}
		defer resp.Body.Close()
		data, err := io.ReadAll(io.LimitReader(resp.Body, 1<<20))
		if err != nil {
			t.Fatal(err)
		}
		return resp.StatusCode, data
	}
	denied := func(status int) {
		t.Helper()
		if status != 401 && status != 403 {
			t.Fatalf("expected access denial, got HTTP %d", status)
		}
	}
	status, _ := send("", alias, false, false)
	denied(status)
	status, _ = send(key, "unassigned-model", false, false)
	denied(status)
	status, data := send(key, alias, true, false)
	if status != 200 || !bytes.Contains(data, []byte("data: [DONE]")) || !bytes.Contains(data, []byte(`"content":`)) {
		t.Fatalf("stream failed, HTTP %d", status)
	}
	t.Log("completed authenticated stream, traceparent", trace)
	status, data = send(key, alias, false, true)
	var completion struct {
		Choices []struct {
			Message struct {
				ToolCalls []struct {
					Function struct{ Name, Arguments string }
				} `json:"tool_calls"`
			}
		}
	}
	if status != 200 || json.Unmarshal(data, &completion) != nil || len(completion.Choices) != 1 || len(completion.Choices[0].Message.ToolCalls) != 1 {
		t.Fatalf("missing tool call, HTTP %d", status)
	}
	call := completion.Choices[0].Message.ToolCalls[0].Function
	var args struct{ City string }
	if call.Name != "lookup" || json.Unmarshal([]byte(call.Arguments), &args) != nil || !strings.EqualFold(args.City, "Oslo") {
		t.Fatal("incorrect tool call")
	}
	if standby != "" {
		for _, target := range []string{standby, deployment} {
			retry(func() error { return c.Apply(ctx, id, alias, target, "qwen3:0.6b") })
			status, data = send(key, alias, false, false)
			if status != 200 || !json.Valid(data) {
				t.Fatalf("cutover inference returned HTTP %d", status)
			}
		}
	}
	// Each successful inference consumes one request from this key's allowance.
	status, _ = send(key, alias, false, false)
	if status != http.StatusTooManyRequests {
		t.Fatalf("rate limit returned HTTP %d", status)
	}
	if err := revoke(); err != nil {
		t.Fatal(err)
	}
	cleanup = false
	status, _ = send(key, alias, false, false)
	denied(status)
	want := 2
	if standby != "" {
		want++
		if upstreamCount(standby) != standbyStart+1 {
			t.Fatal("unexpected standby engine request count")
		}
	}
	if got := upstreamCount(deployment) - start; got != want {
		t.Fatalf("expected %d upstream requests, got %d", want, got)
	}
	retry(func() error {
		req, err := http.NewRequestWithContext(ctx, http.MethodGet, "http://127.0.0.1:15050/api/3.0/mlflow/traces/get?trace_id=tr-"+trace, nil)
		if err != nil {
			return err
		}
		resp, err := (&http.Client{Timeout: 5 * time.Second}).Do(req)
		if err != nil {
			return err
		}
		defer resp.Body.Close()
		data, err := io.ReadAll(io.LimitReader(resp.Body, 1<<20))
		if err != nil {
			return err
		}
		if resp.StatusCode != http.StatusOK || !bytes.Contains(data, []byte(deployment)) || !bytes.Contains(data, []byte(alias)) || !bytes.Contains(data, []byte("gen_ai.usage.input_tokens")) {
			return fmt.Errorf("waiting for model and usage in correlated trace")
		}
		for _, secret := range []string{"Gridhelm-canary-" + trace, key, c.key, "Call lookup for Oslo"} {
			if bytes.Contains(data, []byte(secret)) {
				t.Fatal("sensitive value in persisted trace")
			}
		}
		return nil
	})
	gatewayContainer := os.Getenv("GRIDHELM_M2_TEST_GATEWAY_CONTAINER")
	if gatewayContainer == "" {
		gatewayContainer = "gridhelm-dev-gateway-1"
	}
	logs, err := exec.Command("docker", "--context", "orbstack", "logs", "--since", "5m", gatewayContainer).CombinedOutput()
	if err != nil {
		t.Fatal("read gateway logs", err)
	}
	for _, s := range []string{"Gridhelm-canary-" + trace, key, c.key} {
		if bytes.Contains(logs, []byte(s)) {
			t.Fatal("sensitive value in gateway log")
		}
	}
	retry(func() error { return c.Remove(ctx, id, alias) })
}
