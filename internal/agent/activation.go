package agent

import (
	"bytes"
	"context"
	"crypto/subtle"
	"encoding/json"
	"errors"
	"io"
	"net"
	"net/http"
	"net/http/httputil"
	"net/url"
	"strings"
	"sync"
	"time"

	pb "github.com/ThomasHeinThura/gridhelm/proto/agent/v1"
	"google.golang.org/protobuf/proto"
)

type activationProxy struct {
	mu                    sync.Mutex
	desired               *pb.DesiredContainer
	state                 string
	active, waiting       int
	sleeping, waking      bool
	lastFinished, started time.Time
	changed               chan struct{}
	wake                  func(context.Context, *pb.ActivationRequest) (*pb.DesiredContainer, error)
	node                  string
	transport             http.RoundTripper
}

func newActivation(node string, wake func(context.Context, *pb.ActivationRequest) (*pb.DesiredContainer, error)) *activationProxy {
	return &activationProxy{node: node, wake: wake, changed: make(chan struct{}), transport: &http.Transport{DisableKeepAlives: true, DialContext: (&net.Dialer{Timeout: 3 * time.Second}).DialContext, ResponseHeaderTimeout: 30 * time.Second}}
}
func (p *activationProxy) notify() { close(p.changed); p.changed = make(chan struct{}) }

// Only the worker's serial reconciliation loop may change the container.
func (p *activationProxy) plan(d *pb.DesiredContainer) (*pb.DesiredContainer, string) {
	p.mu.Lock()
	defer p.mu.Unlock()
	if p.desired != nil && d.Id == p.desired.Id && d.Generation < p.desired.Generation {
		return nil, p.state
	}
	fresh := p.desired == nil || p.desired.Id != d.Id || p.desired.Generation != d.Generation
	if fresh {
		p.sleeping = false
		p.waking = false
		p.started = time.Time{}
		p.state = "starting"
	}
	p.desired = proto.Clone(d).(*pb.DesiredContainer)
	if d.Id == "" || d.Mode != "on-demand" {
		p.state = ""
		p.notify()
		return d, ""
	}
	if d.Active && p.state != "ready" && p.started.IsZero() {
		p.started = time.Now()
	}
	timedOut := d.Active && p.state != "ready" && !p.started.IsZero() && time.Since(p.started) > time.Duration(d.StartupSeconds)*time.Second
	idleExpired := p.state == "ready" && p.active == 0 && time.Since(p.lastFinished) >= time.Duration(d.IdleSeconds)*time.Second
	if timedOut || idleExpired {
		p.sleeping = true
	}
	stop := d.Stop || !d.Active || p.sleeping
	if stop {
		p.state = "draining"
		p.notify()
		if p.active > 0 {
			return nil, "draining"
		}
		result := proto.Clone(d).(*pb.DesiredContainer)
		result.Stop = true
		result.Drain = false
		return result, ""
	}
	p.notify()
	return d, ""
}
func (p *activationProxy) observe(d *pb.DesiredContainer, state string) {
	p.mu.Lock()
	defer p.mu.Unlock()
	if p.desired == nil || d.Id != p.desired.Id || d.Generation != p.desired.Generation {
		return
	}
	if p.state != "ready" && state == "ready" {
		p.lastFinished = time.Now()
	}
	if state == "ready" {
		p.started = time.Time{}
	}
	p.state = state
	p.notify()
}
func (p *activationProxy) acquire(ctx context.Context, id, key string) (func(), int) {
	p.mu.Lock()
	if p.desired == nil || p.desired.Id != id || p.desired.Mode != "on-demand" {
		p.mu.Unlock()
		return nil, 503
	}
	if subtle.ConstantTimeCompare([]byte(key), []byte(p.desired.ActivationKey)) != 1 || key == "" {
		p.mu.Unlock()
		return nil, 403
	}
	if p.desired.Stop {
		p.mu.Unlock()
		return nil, 503
	}
	deadline := time.Now().Add(time.Duration(p.desired.StartupSeconds) * time.Second)
	queued := p.state != "ready"
	if queued && p.waiting >= int(p.desired.QueueLimit) {
		p.mu.Unlock()
		return nil, 429
	}
	if queued {
		p.waiting++
	}
	p.mu.Unlock()
	defer func() {
		if queued {
			p.mu.Lock()
			p.waiting--
			p.mu.Unlock()
		}
	}()
	ctx, cancel := context.WithDeadline(ctx, deadline)
	defer cancel()
	for {
		p.mu.Lock()
		if p.desired == nil || p.desired.Id != id || p.desired.Stop {
			p.mu.Unlock()
			return nil, 503
		}
		if p.state == "ready" && !p.sleeping {
			p.active++
			p.mu.Unlock()
			return func() { p.mu.Lock(); p.active--; p.lastFinished = time.Now(); p.notify(); p.mu.Unlock() }, 0
		}
		if !p.waking && (p.sleeping || !p.desired.Active || p.state == "failed" || p.state == "idle") {
			p.waking = true
			request := &pb.ActivationRequest{Node: p.node, DeploymentId: id, Generation: p.desired.Generation}
			// Shared activation has its own deadline, independent of any one caller.
			go func() {
				call, done := context.WithTimeout(context.Background(), 5*time.Second)
				defer done()
				_, err := p.wake(call, request)
				p.mu.Lock()
				defer p.mu.Unlock()
				if p.desired == nil || p.desired.Id != request.DeploymentId || p.desired.Generation != request.Generation {
					return
				}
				if err != nil {
					p.waking = false
					p.state = "unavailable"
				}
				p.notify()
			}()
		}
		if p.state == "unavailable" {
			p.mu.Unlock()
			return nil, 503
		}
		changed := p.changed
		p.mu.Unlock()
		select {
		case <-ctx.Done():
			if errors.Is(ctx.Err(), context.DeadlineExceeded) {
				return nil, 504
			}
			return nil, 499
		case <-changed:
		}
	}
}
func (p *activationProxy) ServeHTTP(w http.ResponseWriter, r *http.Request) {
	parts := strings.Split(strings.TrimPrefix(r.URL.Path, "/deployments/"), "/")
	if len(parts) != 4 || parts[1] != "v1" || parts[2] != "chat" || parts[3] != "completions" || r.Method != "POST" || !strings.HasPrefix(r.URL.Path, "/deployments/") {
		http.NotFound(w, r)
		return
	}
	key, bearer := strings.CutPrefix(r.Header.Get("Authorization"), "Bearer ")
	if !bearer {
		key = ""
	}
	// Reading the bounded body lets net/http observe a disconnected cold waiter.
	body, err := io.ReadAll(http.MaxBytesReader(w, r.Body, 2<<20))
	if err != nil {
		http.Error(w, "request body exceeds the supported limit", http.StatusRequestEntityTooLarge)
		return
	}
	if !json.Valid(body) {
		http.Error(w, "invalid inference JSON", http.StatusBadRequest)
		return
	}
	var request map[string]json.RawMessage
	if json.Unmarshal(body, &request) != nil {
		http.Error(w, "invalid inference request", 400)
		return
	}
	var modelName string
	if raw, ok := request["model"]; ok && json.Unmarshal(raw, &modelName) == nil && modelName == "qwen3:0.6b@"+parts[0] {
		request["model"] = json.RawMessage(`"qwen3:0.6b"`)
		body, _ = json.Marshal(request)
	}
	r.Body = io.NopCloser(bytes.NewReader(body))
	r.ContentLength = int64(len(body))
	release, status := p.acquire(r.Context(), parts[0], key)
	if release == nil {
		w.Header().Set("Retry-After", "2")
		http.Error(w, "model activation unavailable", status)
		return
	}
	defer release()
	target, _ := url.Parse("http://gridhelm-" + parts[0] + ":11434")
	proxy := &httputil.ReverseProxy{
		Rewrite: func(pr *httputil.ProxyRequest) {
			pr.SetURL(target)
			pr.Out.URL.Path = "/v1/chat/completions"
			pr.Out.URL.RawPath = ""
			pr.Out.Header.Set("Authorization", "Bearer local-engine")
		},
		Transport:     p.transport,
		FlushInterval: -1,
		ErrorHandler: func(w http.ResponseWriter, r *http.Request, err error) {
			http.Error(w, "engine request interrupted", 502)
		},
	}
	proxy.ServeHTTP(w, r)
}
