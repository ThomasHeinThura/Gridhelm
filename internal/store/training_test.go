package store

import (
	"context"
	"errors"
	"strings"
	"sync"
	"testing"

	"github.com/ThomasHeinThura/gridhelm/plugins/engine/vllm"
	"github.com/jackc/pgx/v5"
)

func trainingDataset(t *testing.T, db Store, ctx context.Context, project, name string, rows int) string {
	t.Helper()
	var id string
	splits := map[string]any{"train": map[string]any{"rows": rows, "sha256": strings.Repeat("1", 64), "bytes": 100}}
	if err := db.Pool.QueryRow(ctx, `INSERT INTO dataset_versions(project,name,idempotency_key,request_digest,splits,issuer,creator)
			VALUES($1,$2,$2,decode(repeat('11',32),'hex'),$3,'issuer','manager') RETURNING id::text`, project, name, splits).Scan(&id); err != nil {
		t.Fatal(err)
	}
	return id
}

func TestTrainingQueueProjectScopeAndRetry(t *testing.T) {
	db, ctx := testStore(t)
	if err := db.Migrate(ctx); err != nil {
		t.Fatal(err)
	}
	if _, err := db.Pool.Exec(ctx, `INSERT INTO projects(name) VALUES ('alpha'),('beta');
		INSERT INTO project_memberships(project,issuer,subject,role) VALUES
			('alpha','issuer','manager','manager'),('alpha','issuer','viewer','viewer'),('beta','issuer','other','manager')`); err != nil {
		t.Fatal(err)
	}
	one := trainingDataset(t, db, ctx, "alpha", "one", 4)
	two := trainingDataset(t, db, ctx, "alpha", "two", 4)
	wrongRows := trainingDataset(t, db, ctx, "alpha", "ineligible", 1)
	foreign := trainingDataset(t, db, ctx, "beta", "outside", 4)
	manager, viewer, other := Actor{"issuer", "manager"}, Actor{"issuer", "viewer"}, Actor{"issuer", "other"}
	req := TrainingRequest{DatasetID: one, Recipe: CPUTrainingRecipe, Key: "stable"}
	if _, err := db.QueueTraining(ctx, "alpha", viewer, req); !errors.Is(err, ErrForbidden) {
		t.Fatal("viewer write", err)
	}
	for id, want := range map[string]error{wrongRows: ErrTrainingDataset, foreign: pgx.ErrNoRows} {
		candidate := req
		candidate.DatasetID = id
		if _, err := db.QueueTraining(ctx, "alpha", manager, candidate); !errors.Is(err, want) {
			t.Fatalf("dataset validation: want %v, got %v", want, err)
		}
	}
	results := make(chan TrainingJob, 2)
	var wg sync.WaitGroup
	for range 2 {
		wg.Go(func() {
			job, err := db.QueueTraining(ctx, "alpha", manager, req)
			if err != nil {
				t.Error(err)
				return
			}
			results <- job
		})
	}
	wg.Wait()
	close(results)
	first, ok := <-results
	replay, replayOK := <-results
	if !ok || !replayOK || first.ID != replay.ID || first.State != "queued" ||
		first.DatasetID != one || first.BaseRevision != vllm.Commit || first.TrainSHA256 != strings.Repeat("1", 64) {
		t.Fatalf("unexpected queue results: %+v %+v", first, replay)
	}
	conflict := req
	conflict.DatasetID = two
	if _, err := db.QueueTraining(ctx, "alpha", manager, conflict); !errors.Is(err, ErrConflict) {
		t.Fatal("changed submission", err)
	}
	if jobs, err := db.TrainingJobs(ctx, "alpha", viewer); err != nil || len(jobs) != 1 || jobs[0].ID != first.ID {
		t.Fatal("viewer queue", jobs, err)
	}
	if _, err := db.TrainingJobs(ctx, "alpha", other); !errors.Is(err, ErrForbidden) {
		t.Fatal("outsider queue", err)
	}
	if _, err := db.TrainingJob(ctx, "beta", other, first.ID); !errors.Is(err, pgx.ErrNoRows) {
		t.Fatal("foreign job ID", err)
	}
	if _, err := db.CancelTraining(ctx, "alpha", viewer, first.ID); !errors.Is(err, ErrForbidden) {
		t.Fatal("viewer cancel", err)
	}
	if _, err := db.CancelTraining(ctx, "beta", other, first.ID); !errors.Is(err, pgx.ErrNoRows) {
		t.Fatal("foreign cancel", err)
	}
	for range 2 {
		if cancelled, err := db.CancelTraining(ctx, "alpha", manager, first.ID); err != nil || cancelled.State != "cancelled" {
			t.Fatal("manager cancel", cancelled, err)
		}
	}
	if job, err := db.QueueTraining(ctx, "alpha", manager, req); err != nil || job.State != "cancelled" || job.ID != first.ID {
		t.Fatal("replaying a cancelled request preserves its state", job, err)
	}
}
