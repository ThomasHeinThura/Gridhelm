package agent

import (
	"bytes"
	"context"
	"encoding/json"
	"io"
	"net/http"
	"os"
	"os/exec"
	"strings"
	"sync"
	"testing"
	"time"

	"github.com/jackc/pgx/v5"
)

func TestMacBookOnDemand(t *testing.T) {
	if os.Getenv("GRIDHELM_M4_TEST") != "1" {
		t.Skip("requires isolated MacBook M4 stack")
	}
	ctx := t.Context()
	client := &http.Client{Timeout: 330 * time.Second}
	control := "http://127.0.0.1:18083"
	name := os.Getenv("GRIDHELM_M4_TEST_NAME")
	if name == "" {
		name = "ondemand-chat"
	}
	call := func(method, path string, body any) (int, []byte) {
		t.Helper()
		var data []byte
		if body != nil {
			data, _ = json.Marshal(body)
		}
		req, _ := http.NewRequestWithContext(ctx, method, control+path, bytes.NewReader(data))
		req.Header.Set("Content-Type", "application/json")
		resp, err := client.Do(req)
		if err != nil {
			t.Fatal(err)
		}
		defer resp.Body.Close()
		b, _ := io.ReadAll(resp.Body)
		return resp.StatusCode, b
	}
	status, raw := call("POST", "/v1/deployments", map[string]any{"name": name, "node": "ops-worker", "profile": "qwen3-0.6b-vllm-cpu", "memory_bytes": 6144 << 20, "disk_bytes": 256 << 20, "mode": "on-demand", "idle_seconds": 15, "queue_limit": 2, "startup_seconds": 300})
	if status != 200 {
		t.Fatalf("placement %d %.500s", status, raw)
	}
	var d struct {
		ID, State  string
		Generation int64
		Proxy      string `json:"proxy_endpoint"`
	}
	json.Unmarshal(raw, &d)
	read := func() {
		_, b := call("GET", "/v1/deployments/"+name, nil)
		if json.Unmarshal(b, &d) != nil {
			t.Fatal("status")
		}
	}
	wait := func(state string) {
		t.Helper()
		until := time.Now().Add(330 * time.Second)
		for time.Now().Before(until) {
			read()
			if d.State == state && d.Proxy != "" {
				return
			}
			time.Sleep(time.Second)
		}
		t.Fatalf("waiting for %s got %s", state, d.State)
	}
	count := func() (string, int) {
		t.Helper()
		b, e := exec.Command("docker", "--context", "orbstack", "ps", "-aq", "--filter", "label=gridhelm.deployment="+d.ID).Output()
		if e != nil {
			t.Fatal(e)
		}
		v := strings.TrimSpace(string(b))
		if v == "" {
			return "", 0
		}
		return v, len(strings.Fields(v))
	}
	wait("idle")
	id, n := count()
	if n != 0 {
		t.Fatal("idle container exists", id)
	}
	db, err := pgx.Connect(ctx, os.Getenv("GRIDHELM_M4_TEST_DSN"))
	if err != nil {
		t.Fatal(err)
	}
	defer db.Close(context.Background())
	var key string
	if db.QueryRow(ctx, "select activation_key from deployments where id=$1", d.ID).Scan(&key) != nil {
		t.Fatal("proxy credential unavailable")
	}
	inference := func(c context.Context, key string) int {
		body := bytes.NewBufferString(`{"model":"qwen3:0.6b","messages":[{"role":"user","content":"Say OK. /no_think"}],"max_tokens":24,"stream":true,"stream_options":{"include_usage":true}}`)
		r, _ := http.NewRequestWithContext(c, "POST", d.Proxy+"/v1/chat/completions", body)
		r.Header.Set("Content-Type", "application/json")
		r.Header.Set("Authorization", "Bearer "+key)
		resp, e := client.Do(r)
		if e != nil {
			return 0
		}
		defer resp.Body.Close()
		b, _ := io.ReadAll(resp.Body)
		if resp.StatusCode == 200 && !bytes.Contains(b, []byte("[DONE]")) {
			return 598
		}
		return resp.StatusCode
	}
	unauthorized := 0
	for until := time.Now().Add(10 * time.Second); time.Now().Before(until); {
		read()
		unauthorized = inference(ctx, "wrong")
		if unauthorized == 403 {
			break
		}
		time.Sleep(200 * time.Millisecond)
	}
	if unauthorized != 403 {
		t.Fatalf("proxy authorization unavailable HTTP %d", unauthorized)
	}
	read()
	if d.Generation != 0 {
		t.Fatal("unauthorized request activated")
	}
	canceled, stop := context.WithCancel(ctx)
	done := make(chan int)
	go func() { done <- inference(canceled, key) }()
	time.Sleep(100 * time.Millisecond)
	stop()
	<-done
	time.Sleep(300 * time.Millisecond)
	var wg sync.WaitGroup
	results := make(chan int, 4)
	for range 4 {
		wg.Go(func() { results <- inference(ctx, key) })
	}
	wg.Wait()
	close(results)
	good, bounded := 0, 0
	for s := range results {
		if s == 200 {
			good++
		} else if s == 429 {
			bounded++
		} else {
			t.Errorf("inference status %d", s)
		}
	}
	if good != 2 || bounded != 2 {
		t.Fatalf("cold queue success=%d rejected=%d", good, bounded)
	}
	wait("ready")
	first, n := count()
	if n != 1 || d.Generation != 1 {
		t.Fatal("duplicate startup", n, d.Generation)
	}
	wait("idle")
	if _, n = count(); n != 0 {
		t.Fatal("idle engine retained")
	}
	if inference(ctx, key) != 200 {
		t.Fatal("later reload failed")
	}
	wait("ready")
	second, n := count()
	if n != 1 || first == second || d.Generation != 2 {
		t.Fatal("reload did not replace exactly one engine", n, d.Generation)
	}
	t.Logf("same deployment %s, generations 1 and 2, 2 completions and 2 queue denials; unauthorized and canceled waiters verified; idle removed engine", d.ID)
	// Leave a ready on-demand model for authenticated gateway and browser qualification.
}
