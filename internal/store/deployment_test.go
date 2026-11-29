package store

import (
	"errors"
	"github.com/ThomasHeinThura/gridhelm/plugins/runtime/docker"
	pb "github.com/ThomasHeinThura/gridhelm/proto/agent/v1"
	"sync"
	"testing"
)

func TestDeploymentReservationAndRecovery(t *testing.T) {
	db, ctx := testStore(t)
	if err := db.Migrate(ctx); err != nil {
		t.Fatal(err)
	}
	if err := db.RecordHeartbeat(ctx, &pb.Heartbeat{NodeName: "local", AgentVersion: "test", MemoryTotalBytes: 8 << 30}); err != nil {
		t.Fatal(err)
	}
	sample := &pb.WorkerSample{Node: "local", AvailableMemory: 6 << 30, AvailableDisk: 1 << 30, ProfileRevision: docker.Revision}
	spec := DeployRequest{Name: "first", Node: "local", Profile: docker.Profile, Memory: docker.MemoryMin, Disk: docker.DiskMin}
	if _, err := db.Place(ctx, spec, true); !errors.Is(err, docker.ErrCapacity) {
		t.Fatalf("missing sample: %v", err)
	}
	if _, err := db.SyncDocker(ctx, sample); err != nil {
		t.Fatal(err)
	}
	if _, err := db.Place(ctx, spec, true); err != nil {
		t.Fatal(err)
	}
	sample.DownloadBytes = sample.AvailableDisk - docker.DiskMin + 1
	if _, err := db.SyncDocker(ctx, sample); err != nil {
		t.Fatal(err)
	}
	if _, err := db.Place(ctx, spec, true); !errors.Is(err, docker.ErrCapacity) {
		t.Fatalf("admitted over disk budget: %v", err)
	}
	sample.DownloadBytes--
	if _, err := db.SyncDocker(ctx, sample); err != nil {
		t.Fatal(err)
	}
	var wg sync.WaitGroup
	results := make(chan Deployment, 2)
	for _, name := range []string{"first", "second"} {
		wg.Go(func() {
			s := spec
			s.Name = name
			d, err := db.Place(ctx, s, false)
			if err == nil {
				results <- d
			} else if !errors.Is(err, docker.ErrCapacity) {
				t.Errorf("concurrent submit: %v", err)
			}
		})
	}
	wg.Wait()
	close(results)
	if len(results) != 1 {
		t.Fatalf("reserved %d workloads", len(results))
	}
	winner := <-results
	list, err := db.ActiveDeployments(ctx, winner.Node)
	if err != nil || len(list) != 1 || list[0].ID != winner.ID {
		t.Fatal("active node inventory", list, err)
	}
	list, err = db.ActiveDeployments(ctx, "other")
	if err != nil || len(list) != 0 {
		t.Fatal("inventory from another node", list, err)
	}
	replay, err := db.Place(ctx, winner.DeployRequest, false)
	if err != nil || replay.ID != winner.ID {
		t.Fatalf("retry: %+v %v", replay, err)
	}
	if _, err = db.Stop(ctx, winner.Name); err != nil {
		t.Fatal(err)
	}
	sample.DeploymentId = winner.ID
	sample.State = "ready"
	desired, err := db.SyncDocker(ctx, sample)
	if err != nil || !desired.Stop || desired.Id != winner.ID {
		t.Fatalf("late start observation: %+v %v", desired, err)
	}
	spec.Name = "next"
	if _, err = db.Place(ctx, spec, true); !errors.Is(err, docker.ErrCapacity) {
		t.Fatal("released before stop confirmation", err)
	}
	sample.Stopping = true
	sample.State = "stopped"
	desired, err = db.SyncDocker(ctx, sample)
	if err != nil || desired.Id != "" {
		t.Fatal("stop confirmation", desired, err)
	}
	if _, err = db.Place(ctx, spec, true); err != nil {
		t.Fatal(err)
	}
}
