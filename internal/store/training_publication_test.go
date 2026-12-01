package store

import (
	"context"
	"errors"
	"strings"
	"testing"

	"github.com/ThomasHeinThura/gridhelm/plugins/engine/vllm"
	"github.com/ThomasHeinThura/gridhelm/plugins/runtime/docker"
	pb "github.com/ThomasHeinThura/gridhelm/proto/agent/v1"
)

type candidateGateway struct {
	pilotGateway
	models               map[string]string
	rejectCandidateProbe bool
}

func (g *candidateGateway) Apply(_ context.Context, _, alias, _, model string) error {
	g.models[alias] = model
	return nil
}

func (g *candidateGateway) Probe(_ context.Context, alias string) error {
	if g.rejectCandidateProbe && strings.HasPrefix(alias, "gh-probe-") {
		return errors.New("candidate probe failed")
	}
	return nil
}

func checkCandidatePublication(t *testing.T, db Store, ctx context.Context, actor Actor, candidate Deployment) {
	t.Helper()
	const alias = "scoped-alias"
	sample := &pb.WorkerSample{Node: "base-worker", AvailableMemory: 6 << 30, AvailableDisk: 1 << 30, ProfileRevision: docker.Revision}
	if err := db.RecordHeartbeat(ctx, &pb.Heartbeat{NodeName: sample.Node, AgentVersion: "test", MemoryTotalBytes: 8 << 30}); err != nil {
		t.Fatal(err)
	}
	if _, err := db.SyncDocker(ctx, sample); err != nil {
		t.Fatal(err)
	}
	base, err := db.Place(ctx, DeployRequest{Name: "base", Node: sample.Node, Profile: docker.Profile, Memory: docker.MemoryMin, Disk: docker.DiskMin}, false)
	if err != nil {
		t.Fatal(err)
	}
	sample.DeploymentId, sample.State = base.ID, "ready"
	if _, err := db.SyncDocker(ctx, sample); err != nil {
		t.Fatal(err)
	}
	r, err := db.Publish(ctx, alias, base.Name)
	if err != nil {
		t.Fatal(err)
	}
	gateway := &candidateGateway{models: make(map[string]string)}
	reconcile := func() {
		t.Helper()
		if _, err := db.Pool.Exec(ctx, "UPDATE local_routes SET next_check=now() WHERE alias=$1", alias); err != nil {
			t.Fatal(err)
		}
		if err := db.ReconcileRoute(ctx, gateway); err != nil {
			t.Fatal(err)
		}
	}
	reconcile()
	if _, err := db.Pool.Exec(ctx, "INSERT INTO projects(name) VALUES ('shared')"); err != nil {
		t.Fatal(err)
	}
	if _, err := db.Pool.Exec(ctx, "INSERT INTO project_routes(project,provider_id) VALUES ('alpha',$1),('shared',$1)", r.ProviderID); err != nil {
		t.Fatal(err)
	}
	if _, err := db.PublishProject(ctx, "alpha", actor, alias, candidate.Name); !errors.Is(err, ErrConflict) {
		t.Fatal("shared route accepted a candidate", err)
	}
	if _, err := db.Pool.Exec(ctx, "DELETE FROM project_routes WHERE project='shared'"); err != nil {
		t.Fatal(err)
	}
	if _, err := db.Pool.Exec(ctx, `INSERT INTO project_keys(project,name,aliases,issuer,creator,state,expires_at)
		VALUES ('shared','previous',ARRAY[$1::text],'issuer','manager','active',now()+interval '1 hour')`, alias); err != nil {
		t.Fatal(err)
	}
	if _, err := db.PublishProject(ctx, "alpha", actor, alias, candidate.Name); !errors.Is(err, ErrConflict) {
		t.Fatal("an unrevoked cross-project key was allowed through the cutover", err)
	}
	if _, err := db.Pool.Exec(ctx, "UPDATE project_keys SET state='revoked' WHERE project='shared'"); err != nil {
		t.Fatal(err)
	}
	publish := func(name string) {
		t.Helper()
		got, err := db.PublishProject(ctx, "alpha", actor, alias, name)
		if err != nil || got.ProviderID != r.ProviderID {
			t.Fatal("project publication changed identity", got, err)
		}
	}
	gateway.rejectCandidateProbe = true
	publish(candidate.Name)
	reconcile()
	if got, err := db.Route(ctx, alias); err != nil || got.VerifiedID != base.ID || gateway.models[alias] != docker.Profile {
		t.Fatal("failed candidate probe changed the stable route", got, err)
	}
	reconcile()
	if got, err := db.Route(ctx, alias); err != nil || got.State != "published" || got.DeploymentID != base.ID {
		t.Fatal("failed candidate did not settle on base", got, err)
	}
	gateway.rejectCandidateProbe = false
	publish(candidate.Name)
	reconcile()
	if got, err := db.Route(ctx, alias); err != nil || got.VerifiedID != candidate.ID || gateway.models[alias] != vllm.AdapterModel {
		t.Fatal("candidate model did not become verified", got, err)
	}
	if _, err := db.Publish(ctx, alias, base.Name); !errors.Is(err, ErrConflict) {
		t.Fatal("unscoped rollback bypassed project ownership", err)
	}
	if _, err := db.Pool.Exec(ctx, "INSERT INTO project_memberships VALUES ('shared','issuer','manager','manager')"); err != nil {
		t.Fatal(err)
	}
	if _, err := db.Pool.Exec(ctx, "INSERT INTO project_routes(project,provider_id) VALUES ('shared',$1)", r.ProviderID); err != nil {
		t.Fatal(err)
	}
	if _, err := db.reserveKey(ctx, "shared", actor, KeyRequest{Name: "late", Aliases: []string{alias}, TTL: 60}); !errors.Is(err, ErrForbidden) {
		t.Fatal("different project obtained a key for the owned alias", err)
	}
	if _, err := db.Pool.Exec(ctx, "DELETE FROM project_routes WHERE project='shared'"); err != nil {
		t.Fatal(err)
	}
	publish(base.Name)
	reconcile()
	if got, err := db.Route(ctx, alias); err != nil || got.VerifiedID != base.ID || gateway.models[alias] != docker.Profile {
		t.Fatal("rollback did not restore base", got, err)
	}
}
