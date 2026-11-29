package store

import (
	"errors"
	"strings"
	"sync"
	"testing"

	"github.com/ThomasHeinThura/gridhelm/plugins/runtime/docker"
	pb "github.com/ThomasHeinThura/gridhelm/proto/agent/v1"
)

func TestWorkerDownloadLifecycle(t *testing.T) {
	db, ctx := testStore(t)
	if err := db.Migrate(ctx); err != nil {
		t.Fatal(err)
	}
	sample := &pb.WorkerSample{Node: "worker", AvailableMemory: 6 << 30, AvailableDisk: 2 << 30, ProfileRevision: docker.Revision}
	syncWorker := func() *pb.DesiredContainer {
		t.Helper()
		d, err := db.SyncDocker(ctx, sample)
		if err != nil {
			t.Fatal(err)
		}
		return d
	}
	for _, node := range []string{"worker", "other"} {
		if err := db.RecordHeartbeat(ctx, &pb.Heartbeat{NodeName: node, AgentVersion: "test", MemoryTotalBytes: 8 << 30}); err != nil {
			t.Fatal(err)
		}
	}
	r := DownloadRequest{Node: sample.Node, Profile: docker.Profile, Revision: docker.Manifest}
	_, total, err := downloadProfile(r)
	if err != nil {
		t.Fatal(err)
	}
	reject := func(req DownloadRequest, key string, want error) {
		t.Helper()
		if _, err := db.RequestDownload(ctx, req, key); !errors.Is(err, want) {
			t.Fatalf("request %q error = %v, want %v", key, err, want)
		}
	}
	syncWorker()
	reject(r, "legacy", docker.ErrCapacity)
	sample.SupportsDownloads = true
	sample.DownloadBytes = total
	sample.AvailableDisk = total + docker.DiskMin - 1
	syncWorker()
	reject(r, "disk", docker.ErrCapacity)
	sample.AvailableDisk++
	syncWorker()
	unpinned := r
	unpinned.Revision = "main"
	reject(unpinned, "invalid", ErrDownloadRequest)
	if _, err := db.Pool.Exec(ctx, "UPDATE docker_workers SET sampled_at=now()-interval '1 minute' WHERE node=$1", sample.Node); err != nil {
		t.Fatal(err)
	}
	reject(r, "stale", docker.ErrCapacity)
	syncWorker()

	var wg sync.WaitGroup
	results := make(chan Download, 3)
	for _, key := range []string{"first", "second", "first"} {
		wg.Go(func() {
			d, err := db.RequestDownload(ctx, r, key)
			if err != nil {
				t.Error(err)
				return
			}
			results <- d
		})
	}
	wg.Wait()
	close(results)
	var id string
	for d := range results {
		if id != "" && d.ID != id || d.State != "queued" || d.TotalBytes != total {
			t.Fatal("duplicate request", d)
		}
		id = d.ID
	}
	if id == "" {
		t.Fatal("no operation")
	}
	other := r
	other.Node = "other"
	reject(other, "first", ErrConflict)
	spec := DeployRequest{Name: "blocked", Node: r.Node, Profile: r.Profile, Memory: docker.MemoryMin, Disk: docker.DiskMin}
	if _, err := db.Place(ctx, spec, true); !errors.Is(err, docker.ErrCapacity) {
		t.Fatal("placement during transfer", err)
	}
	if d := syncWorker(); d.Id != "" || d.Download.GetId() != id {
		t.Fatal("download dispatched as deployment", d)
	}

	sample.Download = &pb.DownloadObservation{Id: id, State: "downloading", VerifiedBytes: 100}
	sample.DownloadBytes -= 100
	syncWorker()
	if d, err := db.Download(ctx, id); err != nil || d.VerifiedBytes != 100 || d.State != "downloading" {
		t.Fatal("progress", d, err)
	}
	if d, err := db.CancelDownload(ctx, id); err != nil || d.State != "cancelling" {
		t.Fatal("cancel request", d, err)
	}
	sample.Download.State = "succeeded"
	if d := syncWorker(); !d.Download.GetCancel() {
		t.Fatal("late completion displaced cancel", d)
	}
	sample.Node = "other"
	sample.Download.State = "cancelled"
	syncWorker()
	if d, err := db.Download(ctx, id); err != nil || d.State != "cancelling" {
		t.Fatal("other worker changed operation", d, err)
	}
	sample.Node = r.Node
	if d := syncWorker(); d.Download != nil {
		t.Fatal("cancelled operation still dispatched", d)
	}
	if d, err := db.RequestDownload(ctx, r, "second"); err != nil || d.ID != id || d.State != "cancelled" {
		t.Fatal("replay after cancellation", d, err)
	}
	next, err := db.RequestDownload(ctx, r, "retry")
	if err != nil || next.ID == id {
		t.Fatal("retry", next, err)
	}
	if d := syncWorker(); d.Download.GetId() != next.ID {
		t.Fatal("retry dispatch", d)
	}
	sample.Download = &pb.DownloadObservation{Id: next.ID, State: "failed", Detail: "download failed size or SHA-256 verification"}
	syncWorker()
	if d, err := db.Download(ctx, next.ID); err != nil || d.State != "failed" || d.Detail == "" {
		t.Fatal("failure", d, err)
	}

	final, err := db.RequestDownload(ctx, r, "again")
	if err != nil {
		t.Fatal(err)
	}
	if d := syncWorker(); d.Download.GetId() != final.ID {
		t.Fatal("final dispatch", d)
	}
	sample.Download = nil
	if d := syncWorker(); d.Download.GetId() != final.ID {
		t.Fatal("reconnect must resume same operation", d)
	}
	sample.Download = &pb.DownloadObservation{Id: final.ID, State: "succeeded", VerifiedBytes: total - 1}
	if d := syncWorker(); d.Download.GetId() != final.ID {
		t.Fatal("accepted incomplete success report", d)
	}
	sample.DownloadBytes = 0
	sample.Download.VerifiedBytes = total
	syncWorker()
	if d, err := db.Download(ctx, final.ID); err != nil || d.State != "succeeded" || d.VerifiedBytes != total {
		t.Fatal("completed download", d, err)
	}
	spec.DownloadID = final.ID
	if _, err := db.Place(ctx, spec, true); !errors.Is(err, docker.ErrCapacity) || !strings.Contains(err.Error(), "complete cache") {
		t.Fatal("missing cache sample was eligible", err)
	}
	sample.Download = nil
	complete := true
	sample.CacheComplete = &complete
	syncWorker()
	incompatible := spec
	incompatible.Profile, incompatible.Memory = "qwen3-0.6b-vllm-cpu", 6<<30
	if _, err := db.Place(ctx, incompatible, true); !errors.Is(err, docker.ErrCapacity) || !strings.Contains(err.Error(), "different pinned profile") {
		t.Fatal("different profile was eligible", err)
	}
	sample.Node = other.Node
	syncWorker()
	sample.Node = r.Node
	incompatible = spec
	incompatible.Node = other.Node
	if _, err := db.Place(ctx, incompatible, true); !errors.Is(err, docker.ErrCapacity) || !strings.Contains(err.Error(), "different worker") {
		t.Fatal("different worker was eligible", err)
	}
	incompatible = spec
	incompatible.DownloadID = next.ID
	if _, err := db.Place(ctx, incompatible, true); !errors.Is(err, docker.ErrCapacity) || !strings.Contains(err.Error(), "not verified") {
		t.Fatal("failed download was eligible", err)
	}
	preview, err := db.Place(ctx, spec, true)
	if err != nil || preview.DownloadID != final.ID || preview.DownloadBytes == nil || *preview.DownloadBytes != 0 {
		t.Fatal("verified cache preview", preview, err)
	}
	placed, err := db.Place(ctx, spec, false)
	if err != nil || placed.DownloadID != final.ID {
		t.Fatal("verified transfer did not release reservation", placed, err)
	}
	reject(r, "busy", docker.ErrCapacity)
	if d := syncWorker(); !d.CacheOnly || d.Id != placed.ID {
		t.Fatal("cache-only mode was lost", d)
	}
	sample.CacheComplete = nil
	if d := syncWorker(); d.Id != "" {
		t.Fatal("legacy agent received cache-only start", d)
	}
	if _, err := db.Stop(ctx, placed.Name); err != nil {
		t.Fatal(err)
	}
	if d := syncWorker(); !d.Stop || d.Id != placed.ID {
		t.Fatal("legacy agent cannot stop retained deployment", d)
	}
}
