package store

import (
	"bytes"
	"context"
	"crypto/sha256"
	"encoding/json"
	"errors"
	"fmt"
	"time"

	"github.com/ThomasHeinThura/gridhelm/internal/dataset"
	"github.com/jackc/pgx/v5"
)

type DatasetVersion struct {
	ID        string                   `json:"id"`
	Project   string                   `json:"project"`
	Name      string                   `json:"name"`
	Site      string                   `json:"site"`
	Format    string                   `json:"format"`
	Splits    map[string]dataset.Split `json:"splits"`
	CreatedAt time.Time                `json:"created_at"`
}

const datasetFields = "id::text,project,name,site,splits,created_at"

func readDataset(row pgx.Row) (DatasetVersion, error) {
	d := DatasetVersion{Format: "prompt-response-jsonl-v1"}
	err := row.Scan(&d.ID, &d.Project, &d.Name, &d.Site, &d.Splits, &d.CreatedAt)
	return d, err
}

func (s Store) CheckDatasetWrite(ctx context.Context, project string, actor Actor) error {
	tx, err := s.Pool.Begin(ctx)
	if err != nil {
		return err
	}
	defer tx.Rollback(ctx)
	return projectAccess(ctx, tx, project, actor, true)
}

func (s Store) RegisterDataset(ctx context.Context, project string, actor Actor, staged *dataset.Staged) (DatasetVersion, bool, error) {
	canonical, err := json.Marshal(staged.Manifest)
	if err != nil {
		return DatasetVersion{}, false, err
	}
	digest := sha256.Sum256(canonical)
	tx, err := s.Pool.Begin(ctx)
	if err != nil {
		return DatasetVersion{}, false, err
	}
	defer tx.Rollback(ctx)
	if err := projectAccess(ctx, tx, project, actor, true); err != nil {
		return DatasetVersion{}, false, err
	}
	d, err := readDataset(tx.QueryRow(ctx, `INSERT INTO dataset_versions(project,name,idempotency_key,request_digest,splits,issuer,creator)
		VALUES($1,$2,$3,$4,$5,$6,$7) ON CONFLICT(project,idempotency_key) DO NOTHING RETURNING `+datasetFields,
		project, staged.Manifest.Name, staged.Manifest.Key, digest[:], staged.Splits, actor.Issuer, actor.Subject))
	if errors.Is(err, pgx.ErrNoRows) {
		var id string
		var claim []byte
		err := tx.QueryRow(ctx, "SELECT id::text,request_digest FROM dataset_versions WHERE project=$1 AND idempotency_key=$2",
			project, staged.Manifest.Key).Scan(&id, &claim)
		if err != nil {
			return DatasetVersion{}, false, err
		}
		if !bytes.Equal(claim, digest[:]) {
			return DatasetVersion{}, false, fmt.Errorf("%w: idempotency key already used for a different dataset", ErrConflict)
		}
		d, err := readDataset(tx.QueryRow(ctx, "SELECT "+datasetFields+" FROM dataset_versions WHERE project=$1 AND id=$2", project, id))
		return d, false, err
	}
	if err != nil {
		return DatasetVersion{}, false, err
	}
	if err := staged.Publish(d.ID); err != nil {
		return DatasetVersion{}, false, err
	}
	err = tx.Commit(ctx)
	if !errors.Is(err, pgx.ErrTxCommitRollback) {
		// A lost response can mean the version committed with the published files.
		staged.Keep()
	}
	return d, true, err
}

func (s Store) ListDatasets(ctx context.Context, project string, actor Actor) ([]DatasetVersion, error) {
	tx, err := s.Pool.Begin(ctx)
	if err != nil {
		return nil, err
	}
	defer tx.Rollback(ctx)
	if err := projectAccess(ctx, tx, project, actor, false); err != nil {
		return nil, err
	}
	rows, err := tx.Query(ctx, "SELECT "+datasetFields+" FROM dataset_versions WHERE project=$1 ORDER BY created_at DESC,id DESC LIMIT 100", project)
	if err != nil {
		return nil, err
	}
	defer rows.Close()
	versions := []DatasetVersion{}
	for rows.Next() {
		d, err := readDataset(rows)
		if err != nil {
			return nil, err
		}
		versions = append(versions, d)
	}
	return versions, rows.Err()
}

func (s Store) Dataset(ctx context.Context, project string, actor Actor, id string) (DatasetVersion, error) {
	tx, err := s.Pool.Begin(ctx)
	if err != nil {
		return DatasetVersion{}, err
	}
	defer tx.Rollback(ctx)
	if err := projectAccess(ctx, tx, project, actor, false); err != nil {
		return DatasetVersion{}, err
	}
	return readDataset(tx.QueryRow(ctx, "SELECT "+datasetFields+" FROM dataset_versions WHERE project=$1 AND id=$2", project, id))
}
