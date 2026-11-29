package store

import (
	"errors"
	"strings"
	"sync"
	"testing"

	"github.com/ThomasHeinThura/gridhelm/plugins/engine/vllm"
	"github.com/ThomasHeinThura/gridhelm/plugins/runtime/docker"
	pb "github.com/ThomasHeinThura/gridhelm/proto/agent/v1"
)

func TestTrainingAdmissionAndConfirmedRelease(t *testing.T) {
	db, ctx := testStore(t)
	if err := db.Migrate(ctx); err != nil {
		t.Fatal(err)
	}
	if _, err := db.Pool.Exec(ctx, `INSERT INTO projects(name) VALUES ('alpha');
		INSERT INTO project_memberships(project,issuer,subject,role) VALUES
		('alpha','issuer','manager','manager'),('alpha','issuer','viewer','viewer')`); err != nil {
		t.Fatal(err)
	}
	actor := Actor{"issuer", "manager"}
	dataset := trainingDataset(t, db, ctx, "alpha", "cpu", 4)
	job, err := db.QueueTraining(ctx, "alpha", actor, TrainingRequest{DatasetID: dataset, Recipe: CPUTrainingRecipe, Key: "train"})
	if err != nil {
		t.Fatal(err)
	}
	fresh := func(node string) {
		t.Helper()
		if err := db.RecordHeartbeat(ctx, &pb.Heartbeat{NodeName: node, AgentVersion: "test", MemoryTotalBytes: 8 << 30}); err != nil {
			t.Fatal(err)
		}
	}
	fresh("worker")
	fresh("other")
	complete := true
	sample := func(node string) *pb.WorkerSample {
		return &pb.WorkerSample{Node: node, AvailableMemory: cpuTrainingMemory + docker.MemoryHeadroom, AvailableDisk: 8 << 30,
			ProfileRevision: vllm.Revision, SupportsDownloads: true, CacheComplete: &complete,
			ActivationEndpoint: "http://worker:11435", TrainingReadiness: &pb.TrainingReadiness{ArtifactDiskBytes: cpuTrainingDisk}}
	}
	check := func(sample *pb.WorkerSample) *pb.DesiredContainer {
		t.Helper()
		desired, err := db.SyncDocker(ctx, sample)
		if err != nil {
			t.Fatal(err)
		}
		return desired
	}
	worker := sample("worker")
	worker.TrainingReadiness.ArtifactDiskBytes--
	if check(worker).Training != nil {
		t.Fatal("trained with insufficient artifact disk")
	}
	worker.TrainingReadiness.ArtifactDiskBytes++
	worker.AvailableMemory--
	if check(worker).Training != nil {
		t.Fatal("trained with insufficient memory")
	}
	worker.AvailableMemory++
	worker.CacheComplete = nil
	if check(worker).Training != nil {
		t.Fatal("trained without an exact verified cache")
	}
	worker.CacheComplete = &complete
	if _, err := db.Pool.Exec(ctx, "UPDATE nodes SET last_seen=now()-interval '1 minute' WHERE name=$1", worker.Node); err != nil {
		t.Fatal(err)
	}
	if check(worker).Training != nil {
		t.Fatal("trained without a fresh heartbeat")
	}
	fresh(worker.Node)

	spec := DeployRequest{Name: "idle-serving", Node: worker.Node, Profile: vllm.Profile,
		Memory: vllm.MemoryMin, Disk: docker.DiskMin, Mode: "on-demand"}
	deployed, err := db.Place(ctx, spec, false)
	if err != nil {
		t.Fatal(err)
	}
	if desired := check(worker); desired.Training != nil || desired.Id != deployed.ID {
		t.Fatalf("idle serving reservation was not protected: %v", desired)
	}
	deployed, err = db.Stop(ctx, deployed.Name)
	if err != nil {
		t.Fatal(err)
	}
	worker.DeploymentId, worker.Stopping, worker.State = deployed.ID, true, "stopped"
	worker.Generation = deployed.Generation
	worker.TrainingReadiness = nil
	check(worker)

	other := sample("other")
	other.TrainingReadiness = nil
	check(other)
	request := DownloadRequest{Node: other.Node, Profile: vllm.Profile, Revision: vllm.Commit}
	download, err := db.RequestDownload(ctx, request, "before-training")
	if err != nil {
		t.Fatal(err)
	}
	other.TrainingReadiness = &pb.TrainingReadiness{ArtifactDiskBytes: cpuTrainingDisk}
	if desired := check(other); desired.Training != nil || desired.Download.GetId() != download.ID {
		t.Fatalf("download reservation was not protected: %v", desired)
	}
	if _, err := db.CancelDownload(ctx, download.ID); err != nil {
		t.Fatal(err)
	}
	other.Download = &pb.DownloadObservation{Id: download.ID, State: "cancelled"}
	other.TrainingReadiness = nil
	check(other)

	type result struct {
		node       string
		assignment *pb.DesiredTraining
	}
	results := make(chan result, 2)
	var wg sync.WaitGroup
	for _, node := range []string{"worker", "other"} {
		wg.Go(func() {
			desired, err := db.SyncDocker(ctx, sample(node))
			if err != nil {
				t.Error(err)
				return
			}
			if desired.Training != nil {
				results <- result{node, desired.Training}
			}
		})
	}
	wg.Wait()
	close(results)
	if len(results) != 1 {
		t.Fatalf("workers claimed the same job %d times", len(results))
	}
	win := <-results
	if win.assignment.JobId != job.ID || win.assignment.MemoryBytes != cpuTrainingMemory || win.assignment.DiskBytes != cpuTrainingDisk ||
		win.assignment.DatasetId != dataset || win.assignment.TrainSha256 != job.TrainSHA256 {
		t.Fatalf("incorrect desired training: %v", win.assignment)
	}
	spec.Node, spec.Name = win.node, "blocked-serving"
	request.Node = win.node
	if _, err := db.Place(ctx, spec, true); !errors.Is(err, docker.ErrCapacity) {
		t.Fatal("placement ignored training", err)
	}
	if _, err := db.RequestDownload(ctx, request, "blocked-download"); !errors.Is(err, docker.ErrCapacity) {
		t.Fatal("download ignored training", err)
	}
	blank := sample(win.node)
	blank.TrainingReadiness = nil
	check(blank)
	owner := sample(win.node)
	if desired := check(owner); desired.Training.GetAttemptId() != win.assignment.AttemptId {
		t.Fatalf("reconnect changed the active attempt: %v", desired)
	}
	owner.TrainingStopped = &pb.TrainingStopped{AttemptId: win.assignment.AttemptId, CheckpointSha256: strings.Repeat("1", 64)}
	if _, err := db.SyncDocker(ctx, owner); !errors.Is(err, ErrTrainingStop) {
		t.Fatal("unsolicited stop released training", err)
	}
	if cancelled, err := db.CancelTraining(ctx, "alpha", actor, job.ID); err != nil || cancelled.State != "cancelling" {
		t.Fatal("manager cancellation", cancelled, err)
	}
	for _, node := range []string{"worker", "other"} {
		if node != win.node {
			wrong := sample(node)
			wrong.TrainingStopped = owner.TrainingStopped
			if _, err := db.SyncDocker(ctx, wrong); !errors.Is(err, ErrTrainingStop) {
				t.Fatal("wrong worker acknowledged cancellation", err)
			}
		}
	}
	if _, err := db.Place(ctx, spec, true); !errors.Is(err, docker.ErrCapacity) {
		t.Fatal("reservation released before worker confirmation", err)
	}
	if desired := check(sample(win.node)); desired.Training.GetAttemptId() != win.assignment.AttemptId || !desired.Training.GetCancel() {
		t.Fatalf("worker did not receive cancellation: %v", desired)
	}
	check(owner)
	check(owner)
	if cancelled, err := db.TrainingJob(ctx, "alpha", actor, job.ID); err != nil || cancelled.State != "cancelled" {
		t.Fatal("confirmed state", cancelled, err)
	}
	if _, err := db.Place(ctx, spec, true); err != nil {
		t.Fatal("placement blocked after verified stop", err)
	}

	resume := TrainingResumeRequest{CheckpointSHA256: strings.Repeat("1", 64), Key: "resume"}
	if _, err := db.ResumeTraining(ctx, "alpha", Actor{"issuer", "viewer"}, job.ID, resume); !errors.Is(err, ErrForbidden) {
		t.Fatal("viewer resume", err)
	}
	wrongCheckpoint := resume
	wrongCheckpoint.CheckpointSHA256 = strings.Repeat("2", 64)
	if _, err := db.ResumeTraining(ctx, "alpha", actor, job.ID, wrongCheckpoint); !errors.Is(err, ErrTrainingCheckpoint) {
		t.Fatal("unverified checkpoint resumed", err)
	}
	for range 2 {
		if resumed, err := db.ResumeTraining(ctx, "alpha", actor, job.ID, resume); err != nil || resumed.ID != job.ID || resumed.State != "queued" {
			t.Fatal("resume failed to preserve the same job ID", resumed, err)
		}
	}
	if _, err := db.ResumeTraining(ctx, "alpha", actor, job.ID, wrongCheckpoint); !errors.Is(err, ErrConflict) {
		t.Fatal("resume reused a key with different input", err)
	}
	for _, node := range []string{"worker", "other"} {
		if node != win.node && check(sample(node)).Training != nil {
			t.Fatal("resume was assigned outside of the checkpoint's worker")
		}
	}
	resumed := check(sample(win.node)).Training
	if resumed.GetJobId() != job.ID || resumed.GetAttemptId() == win.assignment.AttemptId ||
		resumed.GetResumeAttemptId() != win.assignment.AttemptId || resumed.GetResumeCheckpointSha256() != resume.CheckpointSHA256 {
		t.Fatalf("resume assignment did not preserve checkpoint provenance: %v", resumed)
	}
	if _, err := db.CancelTraining(ctx, "alpha", actor, job.ID); err != nil {
		t.Fatal(err)
	}
	owner.TrainingStopped = &pb.TrainingStopped{AttemptId: resumed.AttemptId}
	check(owner)
	if _, err := db.QueueTraining(ctx, "alpha", actor, TrainingRequest{DatasetID: dataset, Recipe: CPUTrainingRecipe, Key: "race"}); err != nil {
		t.Fatal(err)
	}
	admitted := make(chan string, 3)
	wg.Go(func() {
		desired, err := db.SyncDocker(ctx, sample(win.node))
		if err != nil {
			t.Error(err)
		} else if desired.Training != nil {
			admitted <- "training"
		}
	})
	wg.Go(func() {
		if _, err := db.Place(ctx, spec, false); err == nil {
			admitted <- "serving"
		} else if !errors.Is(err, docker.ErrCapacity) {
			t.Error(err)
		}
	})
	wg.Go(func() {
		if _, err := db.RequestDownload(ctx, request, "parallel-download"); err == nil {
			admitted <- "download"
		} else if !errors.Is(err, docker.ErrCapacity) {
			t.Error(err)
		}
	})
	wg.Wait()
	close(admitted)
	if len(admitted) != 1 {
		t.Fatalf("expected one owner of the node reservation, got %d", len(admitted))
	}
}
