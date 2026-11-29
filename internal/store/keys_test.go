package store

import (
	"context"
	"errors"
	"github.com/ThomasHeinThura/gridhelm/plugins/runtime/docker"
	pb "github.com/ThomasHeinThura/gridhelm/proto/agent/v1"
	"testing"
	"time"
)

type uncertainKeys struct {
	issued     int
	id         string
	failDelete bool
}

func (g *uncertainKeys) Issue(_ context.Context, id, project string, aliases []string, ttl int) (string, time.Time, error) {
	g.issued++
	g.id = id
	return "", time.Time{}, errors.New("response lost")
}
func (g *uncertainKeys) Revoke(_ context.Context, id, project string) error {
	if g.failDelete || id != g.id {
		return errors.New("unconfirmed")
	}
	return nil
}
func TestUncertainKeyRecoverableByProject(t *testing.T) {
	db, ctx := testStore(t)
	if err := db.Migrate(ctx); err != nil {
		t.Fatal(err)
	}
	const node = "worker"
	if err := db.RecordHeartbeat(ctx, &pb.Heartbeat{NodeName: node, AgentVersion: "test", MemoryTotalBytes: 8 << 30}); err != nil {
		t.Fatal(err)
	}
	sample := &pb.WorkerSample{Node: node, AvailableMemory: 6 << 30, AvailableDisk: 1 << 30, ProfileRevision: docker.Revision}
	if _, err := db.SyncDocker(ctx, sample); err != nil {
		t.Fatal(err)
	}
	d, err := db.Place(ctx, DeployRequest{Name: "engine", Node: node, Profile: docker.Profile, Memory: docker.MemoryMin, Disk: docker.DiskMin}, false)
	if err != nil {
		t.Fatal(err)
	}
	sample.DeploymentId = d.ID
	sample.State = "ready"
	if _, err = db.SyncDocker(ctx, sample); err != nil {
		t.Fatal(err)
	}
	r, err := db.Publish(ctx, "chat", "engine")
	if err != nil {
		t.Fatal(err)
	}
	if err = db.ReconcileRoute(ctx, pilotGateway{}); err != nil {
		t.Fatal(err)
	}
	if _, err = db.Pool.Exec(ctx, "INSERT INTO projects VALUES('alpha');INSERT INTO project_memberships VALUES('alpha','issuer','owner','manager')"); err != nil {
		t.Fatal(err)
	}
	if _, err = db.Pool.Exec(ctx, "INSERT INTO project_routes VALUES('alpha',$1)", r.ProviderID); err != nil {
		t.Fatal(err)
	}
	// A failed promotion must keep the verified alias usable for new project keys.
	if _, err := db.Pool.Exec(ctx, "UPDATE local_routes SET reverting=true,candidate_id=gen_random_uuid(),state='degraded',next_check=now() WHERE alias=$1", r.Alias); err != nil {
		t.Fatal(err)
	}
	if err := db.ReconcileRoute(ctx, pilotGateway{}); err != nil {
		t.Fatal(err)
	}
	restored, err := db.Route(ctx, r.Alias)
	if err != nil || restored.State != "published" || restored.VerifiedID != d.ID || restored.Detail == "" {
		t.Fatal(restored, err)
	}
	routes, err := db.NodeRoutes(ctx, node)
	if err != nil || len(routes) != 1 || routes[0].Verified != d.Name || routes[0].Desired != d.Name || routes[0].State != restored.State {
		t.Fatal("node route after rollback", routes, err)
	}
	g := &uncertainKeys{}
	a := Actor{"issuer", "owner"}
	req := KeyRequest{Name: "app", Aliases: []string{"chat"}, TTL: 60}
	if _, err = db.IssueKey(ctx, g, "alpha", a, req); err == nil {
		t.Fatal("acknowledged uncertain create")
	}
	list, err := db.Keys(ctx, "alpha", a)
	if err != nil || len(list) != 1 || list[0].State != "pending" || list[0].Secret != "" {
		t.Fatal(list, err)
	}
	if _, err = db.IssueKey(ctx, g, "alpha", a, req); !errors.Is(err, ErrConflict) || g.issued != 1 {
		t.Fatal("duplicate issue", err)
	}
	if _, err = db.Retire(ctx, "chat"); !errors.Is(err, ErrConflict) {
		t.Fatal("reused alias with unresolved key")
	}
	if _, err = db.RevokeKey(ctx, g, "alpha", Actor{"wrong-issuer", "owner"}, "app"); !errors.Is(err, ErrForbidden) {
		t.Fatal(err)
	}
	g.failDelete = true
	if _, err = db.RevokeKey(ctx, g, "alpha", a, "app"); err == nil {
		t.Fatal("acknowledged failed delete")
	}
	g.failDelete = false
	if k, err := db.RevokeKey(ctx, g, "alpha", a, "app"); err != nil || k.State != "revoked" {
		t.Fatal(k, err)
	}
	if _, err = db.Retire(ctx, "chat"); err != nil {
		t.Fatal(err)
	}
}
