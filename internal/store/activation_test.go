package store

import (
	"errors"
	"github.com/ThomasHeinThura/gridhelm/plugins/runtime/docker"
	pb "github.com/ThomasHeinThura/gridhelm/proto/agent/v1"
	"sync"
	"testing"
)

func TestOnDemandGenerationAndTerminalStop(t *testing.T) {
	db, ctx := testStore(t)
	if err := db.Migrate(ctx); err != nil {
		t.Fatal(err)
	}
	if err := db.RecordHeartbeat(ctx, &pb.Heartbeat{NodeName: "local", AgentVersion: "test", MemoryTotalBytes: 8 << 30}); err != nil {
		t.Fatal(err)
	}
	report := &pb.WorkerSample{Node: "local", AvailableMemory: 6 << 30, AvailableDisk: 2 << 30, ProfileRevision: docker.Revision, ActivationEndpoint: "http://worker:11435", ProxyEndpoint: "http://127.0.0.1:19000"}
	if _, err := db.SyncDocker(ctx, report); err != nil {
		t.Fatal(err)
	}
	spec := DeployRequest{Name: "sleepy", Node: "local", Profile: docker.Profile, Memory: docker.MemoryMin, Disk: docker.DiskMin, Mode: "on-demand"}
	d, err := db.Place(ctx, spec, false)
	if err != nil {
		t.Fatal(err)
	}
	if d.State != "idle" {
		t.Fatal(d)
	}
	if again, err := db.Place(ctx, spec, false); err != nil || again.ID != d.ID {
		t.Fatal("idempotence", err)
	}
	var wg sync.WaitGroup
	for range 5 {
		wg.Go(func() {
			if _, err := db.Activate(ctx, "sleepy", "", "", 0); err != nil {
				t.Error(err)
			}
		})
	}
	wg.Wait()
	current, _ := db.Status(ctx, "sleepy")
	if current.Generation != 1 {
		t.Fatal("duplicate generation", current.Generation)
	}
	report.DeploymentId = d.ID
	report.State = "idle"
	desired, err := db.SyncDocker(ctx, report)
	if err != nil || !desired.Active || desired.Generation != 1 {
		t.Fatal("stale idle overwrote activation", desired, err)
	}
	report.Generation = 1
	report.State = "ready"
	report.Endpoint = "http://127.0.0.1:1111"
	if _, err = db.SyncDocker(ctx, report); err != nil {
		t.Fatal(err)
	}
	// The proxy can already be draining while the last persisted observation is ready.
	if _, err = db.Activate(ctx, "", "local", d.ID, 1); err != nil {
		t.Fatal("wake during unreported idle", err)
	}
	current, _ = db.Status(ctx, "sleepy")
	if current.Generation != 2 {
		t.Fatal("idle transition wake was lost")
	}
	if _, err := db.Stop(ctx, "sleepy"); err != nil {
		t.Fatal(err)
	}
	report.Generation = 2
	report.State = "ready"
	report.Endpoint = "http://127.0.0.1:1111"
	desired, err = db.SyncDocker(ctx, report)
	if err != nil || !desired.Stop || desired.Generation != 3 {
		t.Fatal("stale ready resurrected stop", desired, err)
	}
	report.Generation = 3
	report.Stopping = true
	report.State = "stopped"
	if _, err = db.SyncDocker(ctx, report); err != nil {
		t.Fatal(err)
	}
	if _, err = db.Activate(ctx, "sleepy", "", "", 0); err == nil {
		t.Fatal("terminal stop activated")
	}
	spec.Name = "next"
	if _, err = db.Place(ctx, spec, true); errors.Is(err, docker.ErrCapacity) {
		t.Fatal("reservation leaked")
	}
}
func TestPolicyDefaultsAndBounds(t *testing.T) {
	var spec DeployRequest
	if err := normalizePolicy(&spec); err != nil || spec.Mode != "always" || spec.IdleSeconds != 300 || spec.StartupSeconds != 300 {
		t.Fatal(spec, err)
	}
	for _, s := range []DeployRequest{{Mode: "other"}, {IdleSeconds: -1}, {QueueLimit: 65}, {StartupSeconds: 601}} {
		if normalizePolicy(&s) == nil {
			t.Fatal("invalid policy accepted", s)
		}
	}
}

func TestDeploymentReplayKeepsResolvedDefaults(t *testing.T) {
	db, ctx := testStore(t)
	if err := db.Migrate(ctx); err != nil {
		t.Fatal(err)
	}
	if err := db.RecordHeartbeat(ctx, &pb.Heartbeat{NodeName: "legacy", AgentVersion: "test", MemoryTotalBytes: 8 << 30}); err != nil {
		t.Fatal(err)
	}
	if _, err := db.SyncDocker(ctx, &pb.WorkerSample{Node: "legacy", AvailableMemory: 6 << 30, AvailableDisk: 2 << 30, ProfileRevision: docker.Revision}); err != nil {
		t.Fatal(err)
	}
	spec := DeployRequest{Name: "legacy", Node: "legacy", Profile: docker.Profile, Memory: docker.MemoryMin, Disk: docker.DiskMin}
	d, err := db.Place(ctx, spec, false)
	if err != nil {
		t.Fatal(err)
	}
	if _, err = db.Pool.Exec(ctx, "UPDATE deployments SET startup_seconds=120 WHERE id=$1", d.ID); err != nil {
		t.Fatal(err)
	}
	replay, err := db.Place(ctx, spec, false)
	if err != nil || replay.ID != d.ID || replay.StartupSeconds != 120 {
		t.Fatal("changed a persisted default", replay, err)
	}
}
