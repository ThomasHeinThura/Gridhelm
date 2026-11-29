package api

import (
	"bufio"
	"bytes"
	"context"
	"crypto/sha256"
	"encoding/json"
	"fmt"
	"io"
	"net/http"
	"sort"
	"strings"
	"time"

	"github.com/ThomasHeinThura/gridhelm/internal/store"
	"github.com/ThomasHeinThura/gridhelm/plugins/engine/vllm"
)

const benchPrompt = "List three primary colors. /no_think"

type sample struct {
	Started time.Time `json:"started_at"`
	Input   int       `json:"input_tokens"`
	GapsMS  []float64 `json:"stream_gaps_ms,omitempty"`
	OK      bool      `json:"ok"`
	FirstMS float64   `json:"first_ms"`
	TotalMS float64   `json:"total_ms"`
	Output  int       `json:"output_tokens"`
}
type stage struct {
	Offered    int      `json:"offered_rps"`
	Seconds    float64  `json:"duration_s"`
	Samples    []sample `json:"samples"`
	Achieved   float64  `json:"achieved_rps"`
	Throughput float64  `json:"output_tps"`
	P95        float64  `json:"ttft_p95_ms"`
	Eligible   bool     `json:"eligible"`
}

func benchmarkEndpoint(raw, mode, id string) bool {
	if mode == "on-demand" {
		var found bool
		raw, found = strings.CutSuffix(raw, "/deployments/"+id)
		if !found || strings.HasSuffix(raw, "/") {
			return false
		}
	}
	u, ok := localURL(raw)
	return ok && u.Hostname() == "127.0.0.1" && u.Port() != ""
}

func measure(ctx context.Context, endpoint, key string) sample {
	var s sample
	body, _ := json.Marshal(map[string]any{"model": "qwen3:0.6b", "messages": []map[string]string{{"role": "user", "content": benchPrompt}}, "stream": true, "stream_options": map[string]bool{"include_usage": true}, "temperature": 0, "seed": 7, "max_tokens": 24})
	req, _ := http.NewRequestWithContext(ctx, "POST", endpoint+"/v1/chat/completions", bytes.NewReader(body))
	req.Header.Set("Content-Type", "application/json")
	if key != "" {
		req.Header.Set("Authorization", "Bearer "+key)
	}
	start := time.Now()
	s.Started = start.UTC()
	lastToken := start
	resp, err := toolClient.Do(req)
	if err != nil {
		return s
	}
	defer resp.Body.Close()
	if resp.StatusCode != 200 {
		return s
	}
	scan := bufio.NewScanner(io.LimitReader(resp.Body, 1<<20))
	for scan.Scan() {
		raw, ok := strings.CutPrefix(scan.Text(), "data: ")
		if !ok {
			continue
		}
		if raw == "[DONE]" {
			s.TotalMS = time.Since(start).Seconds() * 1000
			s.OK = s.Output > 0 && s.FirstMS > 0
			return s
		}
		var chunk struct {
			Usage struct {
				Output int `json:"completion_tokens"`
				Input  int `json:"prompt_tokens"`
			}
			Choices []struct {
				Delta struct {
					Content, Reasoning string
					ReasoningContent   string `json:"reasoning_content"`
				}
			}
		}
		if json.Unmarshal([]byte(raw), &chunk) != nil {
			return s
		}
		if len(chunk.Choices) > 0 {
			delta := chunk.Choices[0].Delta
			if delta.Content != "" || delta.Reasoning != "" || delta.ReasoningContent != "" {
				now := time.Now()
				if s.FirstMS == 0 {
					s.FirstMS = now.Sub(start).Seconds() * 1000
				} else {
					s.GapsMS = append(s.GapsMS, now.Sub(lastToken).Seconds()*1000)
				}
				lastToken = now
			}
		}
		if chunk.Usage.Output > 0 {
			s.Output = chunk.Usage.Output
			s.Input = chunk.Usage.Input
		}
	}
	return s
}
func summarize(stage *stage) {
	var times []float64
	for _, s := range stage.Samples {
		if s.OK {
			stage.Throughput += float64(s.Output)
			times = append(times, s.FirstMS)
		}
	}
	sort.Float64s(times)
	if len(times) > 0 {
		stage.P95 = times[(95*len(times)+99)/100-1]
	}
	stage.Throughput /= stage.Seconds
	stage.Achieved = float64(len(times)) / stage.Seconds
	stage.Eligible = len(times) == len(stage.Samples) && len(times) > 0 && stage.P95 <= 3000 && stage.Achieved >= 0.8*float64(stage.Offered)
}
func benchmarks(db store.Store) http.HandlerFunc {
	return func(w http.ResponseWriter, r *http.Request) {
		ctx, cancel := context.WithTimeout(r.Context(), 75*time.Second)
		defer cancel()
		d, err := db.Status(ctx, r.PathValue("name"))
		if err != nil {
			http.Error(w, "deployment unavailable", 404)
			return
		}
		if r.Method == "GET" {
			var runs json.RawMessage
			err = db.Pool.QueryRow(ctx, "SELECT coalesce(jsonb_agg(item ORDER BY id DESC),'[]') FROM (SELECT id,jsonb_build_object('id',id,'at',finished_at,'result',result) item FROM benchmark_runs WHERE deployment_id=$1 ORDER BY id DESC LIMIT 10) b", d.ID).Scan(&runs)
			if err != nil {
				http.Error(w, "results unavailable", 503)
				return
			}
			toolJSON(w, runs)
			return
		}
		if !benchmarkEndpoint(d.Endpoint, d.Mode, d.ID) || d.Revision != vllm.Revision || d.State != "ready" {
			http.Error(w, "ready local vLLM CPU deployment required", 409)
			return
		}
		tx, err := db.Pool.Begin(ctx)
		if err != nil {
			http.Error(w, "benchmark store unavailable", 503)
			return
		}
		defer tx.Rollback(context.Background())
		var locked bool
		if tx.QueryRow(ctx, "SELECT pg_try_advisory_xact_lock(hashtextextended($1,0))", "benchmark:"+d.ID).Scan(&locked) != nil || !locked {
			http.Error(w, "benchmark busy", 409)
			return
		}
		http.NewResponseController(w).SetWriteDeadline(time.Now().Add(80 * time.Second))
		var key string
		if d.Mode == "on-demand" {
			_, key, err = db.ActivationTarget(ctx, d.ID)
			if err != nil {
				http.Error(w, "activation proxy unavailable", 503)
				return
			}
		}
		warm := measure(ctx, d.Endpoint, key)
		if !warm.OK {
			http.Error(w, "warm-up failed", 502)
			return
		}
		stages := []stage{}
		best := 0
		var bestTPS float64
		for _, rate := range []int{1, 2} {
			st := stage{Offered: rate}
			begin := time.Now()
			results := make(chan sample, 4)
			for i := 0; i < 4; i++ {
				select {
				case <-ctx.Done():
					http.Error(w, "benchmark interrupted", 503)
					return
				case <-time.After(time.Until(begin.Add(time.Duration(i) * time.Second / time.Duration(rate)))):
				}
				go func() { results <- measure(ctx, d.Endpoint, key) }()
			}
			for i := 0; i < 4; i++ {
				st.Samples = append(st.Samples, <-results)
			}
			// The final request owns a full arrival interval even when inference finishes early.
			select {
			case <-ctx.Done():
				http.Error(w, "benchmark interrupted", 503)
				return
			case <-time.After(time.Until(begin.Add(4 * time.Second / time.Duration(rate)))):
			}
			st.Seconds = time.Since(begin).Seconds()
			summarize(&st)
			stages = append(stages, st)
			if st.Eligible && st.Throughput > bestTPS {
				best = rate
				bestTPS = st.Throughput
			}
		}
		record := map[string]any{
			"profile": "cpu-stream-v1", "dataset_sha256": fmt.Sprintf("%x", sha256.Sum256([]byte(benchPrompt))),
			"node": d.Node, "deployment_id": d.ID, "revision": d.Revision, "memory_bytes": d.Memory,
			"worker_platform": "linux/arm64", "accelerator": "CPU", "cache": "ready model", "path": "direct engine",
			"warmups": 1, "requests_per_stage": 4, "max_tokens": 24, "temperature": 0, "seed": 7,
			"thresholds": map[string]any{"max_p95_ms": 3000, "min_success": 1, "min_achieved_fraction": 0.8},
			"best_rps":   best, "stages": stages,
		}
		raw, err := json.Marshal(record)
		if err == nil {
			_, err = tx.Exec(ctx, "INSERT INTO benchmark_runs(deployment_id,result,finished_at) VALUES($1,$2,clock_timestamp())", d.ID, raw)
		}
		if err == nil {
			err = tx.Commit(ctx)
		}
		if err != nil {
			http.Error(w, "benchmark result not saved", 503)
			return
		}
		toolJSON(w, record)
	}
}
