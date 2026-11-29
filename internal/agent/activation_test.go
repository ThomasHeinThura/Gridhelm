package agent

import (
	"context"
	"encoding/json"
	"errors"
	"io"
	"net/http"
	"net/http/httptest"
	"strings"
	"sync/atomic"
	"testing"
	"time"

	pb "github.com/ThomasHeinThura/gridhelm/proto/agent/v1"
	"google.golang.org/protobuf/proto"
)

func TestColdActivationCoalescesAndBoundsWaiters(t *testing.T) {
	var calls atomic.Int32
	block := make(chan struct{})
	p := newActivation("worker", func(context.Context, *pb.ActivationRequest) (*pb.DesiredContainer, error) {
		calls.Add(1)
		<-block
		return &pb.DesiredContainer{}, nil
	})
	d := &pb.DesiredContainer{Id: "test", Mode: "on-demand", IdleSeconds: 15, StartupSeconds: 2, QueueLimit: 2, ActivationKey: "secret"}
	p.plan(d)
	p.observe(d, "idle")
	ctx, cancel := context.WithCancel(context.Background())
	done := make(chan int, 2)
	go func() { _, status := p.acquire(ctx, "test", "secret"); done <- status }()
	until := time.Now().Add(time.Second)
	for calls.Load() != 1 && time.Now().Before(until) {
		time.Sleep(time.Millisecond)
	}
	_, status := p.acquire(context.Background(), "test", "wrong")
	if status != 403 {
		t.Fatal(status)
	}
	next, cancelNext := context.WithCancel(context.Background())
	defer cancelNext()
	go func() {
		release, status := p.acquire(next, "test", "secret")
		if release != nil {
			release()
		}
		done <- status
	}()
	for time.Now().Before(until) {
		p.mu.Lock()
		waiting := p.waiting
		p.mu.Unlock()
		if waiting == 2 {
			break
		}
		time.Sleep(time.Millisecond)
	}
	_, status = p.acquire(context.Background(), "test", "secret")
	if status != 429 {
		t.Fatal("queue unbounded", status)
	}
	cancel()
	if <-done != 499 {
		t.Fatal("cancellation not propagated")
	}
	close(block)
	d.Generation = 1
	d.Active = true
	p.plan(d)
	p.observe(d, "ready")
	if status = <-done; status != 0 {
		t.Fatal("shared startup canceled", status)
	}
	if calls.Load() != 1 {
		t.Fatal("duplicate activation", calls.Load())
	}
}
func TestIdleDrainAndStopFence(t *testing.T) {
	p := newActivation("worker", func(context.Context, *pb.ActivationRequest) (*pb.DesiredContainer, error) {
		return nil, errors.New("offline")
	})
	d := &pb.DesiredContainer{Id: "test", Mode: "on-demand", Active: true, Generation: 1, IdleSeconds: 15, StartupSeconds: 30, QueueLimit: 1, ActivationKey: "secret"}
	p.plan(d)
	p.observe(d, "ready")
	release, status := p.acquire(context.Background(), "test", "secret")
	if status != 0 {
		t.Fatal(status)
	}
	p.mu.Lock()
	p.lastFinished = time.Now().Add(-time.Minute)
	p.mu.Unlock()
	plan, _ := p.plan(d)
	if plan == nil || plan.Stop {
		t.Fatal("active stream evicted")
	}
	d.Stop = true
	d.Generation = 2
	plan, state := p.plan(d)
	if plan != nil || state != "draining" {
		t.Fatal("stop failed to drain")
	}
	release()
	plan, _ = p.plan(d)
	if plan == nil || !plan.Stop {
		t.Fatal("did not stop after stream")
	}
	old := proto.Clone(d).(*pb.DesiredContainer)
	old.Stop = false
	old.Generation = 1
	plan, _ = p.plan(old)
	if plan != nil {
		t.Fatal("stale command resurrected stop")
	}
	_, status = p.acquire(context.Background(), "test", "secret")
	if status != 503 {
		t.Fatal("stopped proxy serves", status)
	}
}
func TestColdOfflineAndUnauthorizedNeverWake(t *testing.T) {
	var calls atomic.Int32
	p := newActivation("worker", func(context.Context, *pb.ActivationRequest) (*pb.DesiredContainer, error) {
		calls.Add(1)
		return nil, errors.New("offline")
	})
	d := &pb.DesiredContainer{Id: "test", Mode: "on-demand", IdleSeconds: 15, StartupSeconds: 2, QueueLimit: 1, ActivationKey: "secret"}
	p.plan(d)
	p.observe(d, "idle")
	r := httptest.NewRequest("POST", "/deployments/test/v1/chat/completions", strings.NewReader("{}"))
	w := httptest.NewRecorder()
	p.ServeHTTP(w, r)
	if w.Code != 403 || calls.Load() != 0 {
		t.Fatal("unauthorized activation", w.Code)
	}
	r = httptest.NewRequest("POST", "/deployments/test/v1/chat/completions", strings.NewReader("{}"))
	r.Header.Set("Authorization", "Bearer secret")
	w = httptest.NewRecorder()
	p.ServeHTTP(w, r)
	if w.Code != http.StatusServiceUnavailable || calls.Load() != 1 {
		t.Fatal("cold outage", w.Code)
	}
}
func TestTTLExpiresAfterLastRequestAndStartupDeadline(t *testing.T) {
	p := newActivation("worker", nil)
	d := &pb.DesiredContainer{Id: "test", Mode: "on-demand", Active: true, Generation: 1, IdleSeconds: 15, StartupSeconds: 30, QueueLimit: 1, ActivationKey: "secret"}
	p.plan(d)
	p.observe(d, "ready")
	p.mu.Lock()
	p.lastFinished = time.Now().Add(-time.Minute)
	p.mu.Unlock()
	plan, _ := p.plan(d)
	if plan == nil || !plan.Stop {
		t.Fatal("idle never stopped")
	}
	p.observe(d, "idle")
	d.Generation++
	p.plan(d)
	p.mu.Lock()
	p.started = time.Now().Add(-time.Minute)
	p.mu.Unlock()
	plan, _ = p.plan(d)
	if plan == nil || !plan.Stop {
		t.Fatal("startup deadline ignored")
	}
}

func TestDisconnectedHTTPWaiterReleasesQueue(t *testing.T) {
	p := newActivation("worker", func(context.Context, *pb.ActivationRequest) (*pb.DesiredContainer, error) {
		return &pb.DesiredContainer{}, nil
	})
	d := &pb.DesiredContainer{Id: "test", Mode: "on-demand", IdleSeconds: 15, StartupSeconds: 10, QueueLimit: 1, ActivationKey: "secret"}
	p.plan(d)
	p.observe(d, "idle")
	server := httptest.NewServer(p)
	defer server.Close()
	ctx, cancel := context.WithCancel(context.Background())
	defer cancel()
	request, _ := http.NewRequestWithContext(ctx, "POST", server.URL+"/deployments/test/v1/chat/completions", strings.NewReader("{}"))
	request.Header.Set("Authorization", "Bearer secret")
	done := make(chan struct{})
	go func() {
		resp, _ := server.Client().Do(request)
		if resp != nil {
			resp.Body.Close()
		}
		close(done)
	}()
	until := time.Now().Add(time.Second)
	for time.Now().Before(until) {
		p.mu.Lock()
		n := p.waiting
		p.mu.Unlock()
		if n == 1 {
			break
		}
		time.Sleep(time.Millisecond)
	}
	cancel()
	<-done
	for time.Now().Before(until) {
		p.mu.Lock()
		n := p.waiting
		p.mu.Unlock()
		if n == 0 {
			return
		}
		time.Sleep(time.Millisecond)
	}
	t.Fatal("disconnected HTTP waiter retained queue capacity")
}

type streamTransport func(*http.Request) (*http.Response, error)

func (f streamTransport) RoundTrip(r *http.Request) (*http.Response, error) { return f(r) }
func TestProxyCountsStreamingBodyThroughEOF(t *testing.T) {
	p := newActivation("worker", nil)
	d := &pb.DesiredContainer{Id: "test", Mode: "on-demand", Active: true, Generation: 1, IdleSeconds: 15, StartupSeconds: 30, QueueLimit: 1, ActivationKey: "secret"}
	p.plan(d)
	p.observe(d, "ready")
	reader, writer := io.Pipe()
	entered := make(chan struct{})
	p.transport = streamTransport(func(r *http.Request) (*http.Response, error) {
		if r.URL.Path != "/v1/chat/completions" {
			t.Error("unexpected upstream path")
		}
		var body map[string]any
		if json.NewDecoder(r.Body).Decode(&body) != nil || body["model"] != "qwen3:0.6b" {
			t.Error("provider identity did not resolve to pinned model")
		}
		close(entered)
		return &http.Response{StatusCode: 200, Header: http.Header{"Content-Type": {"text/event-stream"}}, Body: reader}, nil
	})
	req := httptest.NewRequest("POST", "/deployments/test/v1/chat/completions", strings.NewReader(`{"model":"qwen3:0.6b@test"}`))
	req.Header.Set("Authorization", "Bearer secret")
	finished := make(chan struct{})
	go func() { p.ServeHTTP(httptest.NewRecorder(), req); close(finished) }()
	<-entered
	p.mu.Lock()
	p.lastFinished = time.Now().Add(-time.Minute)
	p.mu.Unlock()
	plan, _ := p.plan(d)
	if plan == nil || plan.Stop {
		t.Fatal("stream evicted")
	}
	writer.Close()
	<-finished
	p.mu.Lock()
	leases, last := p.active, p.lastFinished
	p.mu.Unlock()
	if leases != 0 || time.Since(last) > time.Second {
		t.Fatal("EOF did not release lease and reset TTL")
	}
}
func TestLateWakeFailureCannotReplaceReadyGeneration(t *testing.T) {
	p := newActivation("worker", nil)
	failed := make(chan struct{})
	sent := make(chan struct{})
	p.wake = func(context.Context, *pb.ActivationRequest) (*pb.DesiredContainer, error) {
		close(sent)
		<-failed
		return nil, errors.New("old timeout")
	}
	d := &pb.DesiredContainer{Id: "test", Mode: "on-demand", IdleSeconds: 15, StartupSeconds: 2, QueueLimit: 1, ActivationKey: "secret"}
	p.plan(d)
	p.observe(d, "idle")
	done := make(chan int)
	go func() {
		release, status := p.acquire(context.Background(), "test", "secret")
		if release != nil {
			release()
		}
		done <- status
	}()
	<-sent
	d.Generation = 1
	d.Active = true
	p.plan(d)
	p.observe(d, "ready")
	close(failed)
	if status := <-done; status != 0 {
		t.Fatal("stale wake response changed ready state", status)
	}
	p.mu.Lock()
	defer p.mu.Unlock()
	if p.state != "ready" {
		t.Fatal(p.state)
	}
}
