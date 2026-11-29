package api

import (
	"context"
	"encoding/json"
	"fmt"
	"math"
	"net/http"
	"net/url"
	"strconv"
	"strings"
	"time"

	"github.com/ThomasHeinThura/gridhelm/internal/store"
	"github.com/ThomasHeinThura/gridhelm/plugins/engine/vllm"
)

// Prometheus reaches this endpoint through the MacBook's Docker host alias.
func ScrapeTargets(db store.Store) http.HandlerFunc {
	return func(w http.ResponseWriter, r *http.Request) {
		if !privateScraper(r) {
			http.Error(w, "private scrape endpoint", 403)
			return
		}
		rows, err := db.Pool.Query(r.Context(), `SELECT d.id::text,d.node FROM deployments d JOIN docker_workers w ON d.node=w.node WHERE d.state='ready' AND NOT d.stopping AND d.profile_revision=$1 AND w.sampled_at>now()-interval '30 seconds' ORDER BY d.id`, vllm.Revision)
		if err != nil {
			http.Error(w, "inventory unavailable", 503)
			return
		}
		defer rows.Close()
		type group struct {
			Targets []string          `json:"targets"`
			Labels  map[string]string `json:"labels"`
		}
		groups := []group{}
		for rows.Next() {
			var id, node string
			if err := rows.Scan(&id, &node); err != nil {
				http.Error(w, "inventory unavailable", 503)
				return
			}
			groups = append(groups, group{[]string{"gridhelm-" + id + ":11434"}, map[string]string{"deployment_id": id, "node": node}})
		}
		if rows.Err() != nil {
			http.Error(w, "inventory unavailable", 503)
			return
		}
		w.Header().Set("Content-Type", "application/json")
		json.NewEncoder(w).Encode(groups)
	}
}

func privateScraper(r *http.Request) bool {
	return (loopbackHost(r.Host) || strings.Split(r.Host, ":")[0] == "host.docker.internal") && r.Header.Get("Sec-Fetch-Site") == ""
}

// Export only fresh agent observations so Prometheus records gaps during disconnects.
func NodeMetrics(db store.Store) http.HandlerFunc {
	return func(w http.ResponseWriter, r *http.Request) {
		if !privateScraper(r) {
			http.Error(w, "private scrape endpoint", 403)
			return
		}
		nodes, err := db.ListNodes(r.Context())
		if err != nil {
			http.Error(w, "inventory unavailable", 503)
			return
		}
		w.Header().Set("Content-Type", "text/plain; version=0.0.4")
		for _, n := range nodes {
			if n.Status != "online" || time.Since(n.LastSeen) >= 30*time.Second {
				continue
			}
			fmt.Fprintf(w, "gridhelm_node_memory_available_bytes{node=%q} %d\ngridhelm_node_memory_total_bytes{node=%q} %d\n", n.Name, n.MemoryAvailableBytes, n.Name, n.MemoryTotalBytes)
			if n.CacheDiskAvailableBytes != nil && n.DockerSampledAt != nil && time.Since(*n.DockerSampledAt) < 30*time.Second {
				fmt.Fprintf(w, "gridhelm_node_cache_available_bytes{node=%q} %d\n", n.Name, *n.CacheDiskAvailableBytes)
			}
			if n.GPUCount != nil && n.GPUInventorySeenAt != nil && time.Since(*n.GPUInventorySeenAt) < 30*time.Second {
				fmt.Fprintf(w, "gridhelm_node_gpu_count{node=%q} %d\n", n.Name, *n.GPUCount)
			}
		}
	}
}

type metricSpec struct{ name, unit, expression string }

var servingMetrics = []metricSpec{
	{"Host available memory", "GiB", "gridhelm_node_memory_available_bytes{%s} / 1073741824"},
	{"Host memory utilization", "percent", "100 * (1-gridhelm_node_memory_available_bytes{%[1]s}/gridhelm_node_memory_total_bytes{%[1]s})"},
	{"Free cache disk", "GiB", "gridhelm_node_cache_available_bytes{%s} / 1073741824"},
	{"Detected GPUs", "devices", "gridhelm_node_gpu_count{%s}"},
	{"GPU utilization", "percent", "avg(DCGM_FI_DEV_GPU_UTIL{%s})"},
	{"Running requests", "requests", "sum(vllm:num_requests_running{%s})"},
	{"Queued requests", "requests", "sum(vllm:num_requests_waiting{%s})"},
	{"Output throughput", "tokens/s", "sum(rate(vllm:generation_tokens_total{%s}[1m]))"},
	{"First-token latency p95", "s", "histogram_quantile(0.95,sum by(le)(rate(vllm:time_to_first_token_seconds_bucket{%s}[1m])))"},
}

type metricLine struct {
	Name   string       `json:"name"`
	Unit   string       `json:"unit"`
	Points [][2]float64 `json:"points"`
}

func MetricHandler(db store.Store, base string) http.HandlerFunc {
	return func(w http.ResponseWriter, r *http.Request) {
		u, ok := localURL(base)
		if !ok {
			http.Error(w, "local Prometheus is not configured", 503)
			return
		}
		d, err := db.Status(r.Context(), r.PathValue("name"))
		if err != nil {
			http.Error(w, "deployment unavailable", 404)
			return
		}
		now := time.Now().Unix()
		if raw := r.URL.Query().Get("end"); raw != "" {
			end, err := strconv.ParseInt(raw, 10, 64)
			if err != nil || end > now+1 || end < now-86400 {
				http.Error(w, "end must fall within the last day", 400)
				return
			}
			now = end
		}
		ctx, cancel := context.WithTimeout(r.Context(), 6*time.Second)
		defer cancel()
		series := make([]metricLine, 0, len(servingMetrics))
		for _, m := range servingMetrics {
			selector := fmt.Sprintf("node=%q", d.Node)
			if strings.Contains(m.expression, "vllm:") {
				selector += fmt.Sprintf(",deployment_id=%q", d.ID)
			}
			q := fmt.Sprintf(m.expression, selector)
			uri := u.JoinPath("api/v1/query_range")
			uri.RawQuery = url.Values{"query": {q}, "start": {strconv.FormatInt(now-300, 10)}, "end": {strconv.FormatInt(now, 10)}, "step": {"5"}}.Encode()
			request, _ := http.NewRequestWithContext(ctx, "GET", uri.String(), nil)
			resp, err := toolClient.Do(request)
			if err != nil {
				http.Error(w, "Prometheus unavailable", 503)
				return
			}
			var out struct {
				Status string
				Data   struct {
					Result []struct{ Values [][]json.RawMessage }
				}
			}
			err = json.NewDecoder(http.MaxBytesReader(w, resp.Body, 1<<20)).Decode(&out)
			resp.Body.Close()
			if err != nil || resp.StatusCode != 200 || out.Status != "success" || len(out.Data.Result) > 1 {
				http.Error(w, "Prometheus query failed", 502)
				return
			}
			line := metricLine{m.name, m.unit, [][2]float64{}}
			for _, result := range out.Data.Result {
				for _, point := range result.Values {
					var ts float64
					var raw string
					if len(point) != 2 || json.Unmarshal(point[0], &ts) != nil || json.Unmarshal(point[1], &raw) != nil {
						continue
					}
					v, err := strconv.ParseFloat(raw, 64)
					if err == nil && !math.IsNaN(v) && !math.IsInf(v, 0) {
						line.Points = append(line.Points, [2]float64{ts, v})
					}
				}
			}
			series = append(series, line)
		}
		w.Header().Set("Content-Type", "application/json")
		json.NewEncoder(w).Encode(map[string]any{"deployment_id": d.ID, "end": now, "series": series})
	}
}
