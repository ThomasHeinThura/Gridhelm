package store

import (
	"bytes"
	"context"
	"crypto/sha256"
	"encoding/json"
	"errors"
	"fmt"
	"mime/multipart"
	"os"
	"path/filepath"
	"sync"
	"testing"

	"github.com/ThomasHeinThura/gridhelm/internal/dataset"
	"github.com/jackc/pgx/v5"
)

func datasetStage(t *testing.T, ctx context.Context, a *dataset.Artifacts, name, key string) *dataset.Staged {
	t.Helper()
	manifest := dataset.Manifest{Name: name, Key: key, Splits: map[string]string{}}
	names := []string{"train", "validation", "test"}
	records := make(map[string]string)
	for _, split := range names {
		records[split] = fmt.Sprintf("{\"prompt\":%q,\"response\":\"synthetic answer\"}\n", split)
		manifest.Splits[split] = fmt.Sprintf("%x", sha256.Sum256([]byte(records[split])))
	}
	var body bytes.Buffer
	writer := multipart.NewWriter(&body)
	encoded, err := json.Marshal(manifest)
	if err != nil {
		t.Fatal(err)
	}
	if err := writer.WriteField("manifest", string(encoded)); err != nil {
		t.Fatal(err)
	}
	for _, split := range names {
		if err := writer.WriteField(split, records[split]); err != nil {
			t.Fatal(err)
		}
	}
	if err := writer.Close(); err != nil {
		t.Fatal(err)
	}
	s, err := a.Stage(ctx, multipart.NewReader(&body, writer.Boundary()))
	if err != nil {
		t.Fatal(err)
	}
	return s
}

func TestDatasetRegistrationAndProjectScope(t *testing.T) {
	db, ctx := testStore(t)
	if err := db.Migrate(ctx); err != nil {
		t.Fatal(err)
	}
	if _, err := db.Pool.Exec(ctx, `INSERT INTO projects(name) VALUES ('alpha'),('beta');
		INSERT INTO project_memberships(project,issuer,subject,role) VALUES
			('alpha','issuer','manager','manager'),('alpha','issuer','viewer','viewer'),('beta','issuer','other','manager')`); err != nil {
		t.Fatal(err)
	}
	dir := filepath.Join(t.TempDir(), "artifacts")
	if err := os.Mkdir(dir, 0700); err != nil {
		t.Fatal(err)
	}
	a, err := dataset.Open(dir)
	if err != nil {
		t.Fatal(err)
	}
	defer a.Close()
	manager, viewer, other := Actor{"issuer", "manager"}, Actor{"issuer", "viewer"}, Actor{"issuer", "other"}
	for _, actor := range []Actor{viewer, other} {
		if err := db.CheckDatasetWrite(ctx, "alpha", actor); !errors.Is(err, ErrForbidden) {
			t.Fatal("write preflight", err)
		}
	}
	candidates := []*dataset.Staged{
		datasetStage(t, ctx, a, "fixture", "retry"),
		datasetStage(t, ctx, a, "fixture", "retry"),
	}
	type result struct {
		d       DatasetVersion
		created bool
	}
	results := make(chan result, 2)
	var wg sync.WaitGroup
	for _, s := range candidates {
		wg.Go(func() {
			d, created, err := db.RegisterDataset(ctx, "alpha", manager, s)
			if err := errors.Join(err, s.Close()); err != nil {
				t.Error(err)
				return
			}
			results <- result{d, created}
		})
	}
	wg.Wait()
	close(results)
	got := make([]result, 0, 2)
	for r := range results {
		got = append(got, r)
	}
	if len(got) != 2 || got[0].d.ID != got[1].d.ID || got[0].created == got[1].created {
		t.Fatal("concurrent register did not share a durable version", got)
	}
	id := got[0].d.ID
	if versions, err := db.ListDatasets(ctx, "alpha", viewer); err != nil || len(versions) != 1 || versions[0].ID != id {
		t.Fatal("viewer list", versions, err)
	}
	if _, err := db.ListDatasets(ctx, "alpha", other); !errors.Is(err, ErrForbidden) {
		t.Fatal("other project list", err)
	}
	if _, err := db.Dataset(ctx, "alpha", other, id); !errors.Is(err, ErrForbidden) {
		t.Fatal("other project detail", err)
	}
	if _, err := db.Dataset(ctx, "beta", other, id); !errors.Is(err, pgx.ErrNoRows) {
		t.Fatal("cross-project dataset ID", err)
	}
	conflict := datasetStage(t, ctx, a, "changed", "retry")
	if _, _, err := db.RegisterDataset(ctx, "alpha", manager, conflict); !errors.Is(err, ErrConflict) {
		t.Fatal("changed input replay", err)
	}
	if err := conflict.Close(); err != nil {
		t.Fatal(err)
	}
	revoked := datasetStage(t, ctx, a, "revoked", "other-key")
	if _, err := db.Pool.Exec(ctx, "UPDATE project_memberships SET role='viewer' WHERE subject='manager'"); err != nil {
		t.Fatal(err)
	}
	if _, _, err := db.RegisterDataset(ctx, "alpha", manager, revoked); !errors.Is(err, ErrForbidden) {
		t.Fatal("publication after write role changed", err)
	}
	if err := revoked.Close(); err != nil {
		t.Fatal(err)
	}
	entries, err := os.ReadDir(dir)
	if err != nil || len(entries) != 2 || entries[1].Name() != "version-"+id {
		t.Fatal("unexpected staged or published artifacts", entries, err)
	}
}
