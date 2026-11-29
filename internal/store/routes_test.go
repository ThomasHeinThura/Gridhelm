package store

import (
	"context"
	"errors"
	"testing"

	"github.com/ThomasHeinThura/gridhelm/plugins/runtime/docker"
	pb "github.com/ThomasHeinThura/gridhelm/proto/agent/v1"
)

func (g pilotGateway) Matches(context.Context, string, string, string, string) (bool, error) {
	return true, g.applyErr
}

func (g pilotGateway) Probe(context.Context, string) error { return g.applyErr }

type pilotGateway struct{ applyErr error }

func (g pilotGateway) Apply(context.Context, string, string, string, string) error { return g.applyErr }
func (pilotGateway) Remove(context.Context, string, string) error                  { return nil }

func TestLocalRouteRecoveryAndRetirement(t *testing.T) {
	db, ctx := testStore(t)
	if err := db.Migrate(ctx); err != nil {
		t.Fatal(err)
	}
	sample := &pb.WorkerSample{Node: "laptop", AvailableMemory: 6 << 30, AvailableDisk: 1 << 30, ProfileRevision: docker.Revision}
	if err := db.RecordHeartbeat(ctx, &pb.Heartbeat{NodeName: sample.Node, AgentVersion: "test", MemoryTotalBytes: 8 << 30}); err != nil {
		t.Fatal(err)
	}
	if _, err := db.SyncDocker(ctx, sample); err != nil {
		t.Fatal(err)
	}
	spec := DeployRequest{Name: "engine", Node: sample.Node, Profile: docker.Profile, Memory: docker.MemoryMin, Disk: docker.DiskMin}
	d, err := db.Place(ctx, spec, false)
	if err != nil {
		t.Fatal(err)
	}
	if _, err = db.Stage(ctx, "chat", d.Name); !errors.Is(err, ErrConflict) {
		t.Fatal("staged pending engine", err)
	}
	sample.DeploymentId, sample.State = d.ID, "ready"
	if _, err = db.SyncDocker(ctx, sample); err != nil {
		t.Fatal(err)
	}
	first, err := db.Stage(ctx, "chat", d.Name)
	if err != nil {
		t.Fatal(err)
	}
	repeat, err := db.Stage(ctx, "chat", d.Name)
	if err != nil || repeat.ProviderID != first.ProviderID {
		t.Fatal("lost route identity", err)
	}
	if _, err = db.Stop(ctx, d.Name); !errors.Is(err, ErrConflict) {
		t.Fatal("stopped routed engine", err)
	}
	check := func(g pilotGateway, state string) {
		t.Helper()
		if err := db.ReconcileRoute(ctx, g); err != nil {
			t.Fatal(err)
		}
		r, err := db.Route(ctx, "chat")
		if err != nil || r.State != state {
			t.Fatal(r, err)
		}
	}
	check(pilotGateway{errors.New("offline")}, "degraded")
	if _, err = db.Pool.Exec(ctx, "UPDATE local_routes SET next_check=now()"); err != nil {
		t.Fatal(err)
	}
	check(pilotGateway{}, "configured")
	if _, err = db.Retire(ctx, "chat"); err != nil {
		t.Fatal(err)
	}
	check(pilotGateway{}, "removed")
	reused, err := db.Stage(ctx, "chat", d.Name)
	if err != nil || reused.ProviderID == first.ProviderID {
		t.Fatal("alias reuse", err)
	}
	if _, err = db.Retire(ctx, "chat"); err != nil {
		t.Fatal(err)
	}
	check(pilotGateway{}, "removed")
	if _, err = db.Stop(ctx, d.Name); err != nil {
		t.Fatal(err)
	}
}
