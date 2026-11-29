package store

import (
	"bytes"
	"context"
	"crypto/sha256"
	"errors"
	"fmt"
	"regexp"
	"time"

	"github.com/ThomasHeinThura/gridhelm/plugins/engine/vllm"
	"github.com/ThomasHeinThura/gridhelm/plugins/runtime/docker"
	pb "github.com/ThomasHeinThura/gridhelm/proto/agent/v1"
	"github.com/jackc/pgx/v5"
)

var (
	DownloadID         = regexp.MustCompile(`^[0-9a-f]{8}(-[0-9a-f]{4}){3}-[0-9a-f]{12}$`)
	downloadKey        = regexp.MustCompile(`^[A-Za-z0-9_.-]{1,128}$`)
	downloadNode       = regexp.MustCompile(`^[A-Za-z0-9][A-Za-z0-9_.-]{0,252}$`)
	ErrDownloadRequest = errors.New("valid worker, pinned curated revision and idempotency key required")
)

type DownloadRequest struct {
	Node     string `json:"node"`
	Profile  string `json:"profile"`
	Revision string `json:"revision"`
}

type Download struct {
	DownloadRequest
	ID            string    `json:"id"`
	State         string    `json:"state"`
	Detail        string    `json:"detail,omitempty"`
	VerifiedBytes int64     `json:"verified_bytes"`
	TotalBytes    int64     `json:"total_bytes"`
	UpdatedAt     time.Time `json:"updated_at"`
	WorkerStale   bool      `json:"worker_stale"`
}

const downloadActive = "state IN ('queued','downloading','cancelling')"
const downloadSelect = `SELECT d.id::text,d.node,d.profile,d.revision,d.state,d.detail,d.cached_bytes,d.total_bytes,d.updated_at,
	d.` + downloadActive + ` AND least(w.sampled_at,n.last_seen) < clock_timestamp()-interval '30 seconds'
	FROM worker_downloads d JOIN docker_workers w USING(node) JOIN nodes n ON n.name=d.node`
const downloadByID = downloadSelect + " WHERE d.id=$1"

func readDownload(row pgx.Row) (Download, error) {
	var d Download
	err := row.Scan(&d.ID, &d.Node, &d.Profile, &d.Revision, &d.State, &d.Detail, &d.VerifiedBytes, &d.TotalBytes, &d.UpdatedAt, &d.WorkerStale)
	return d, err
}

func (s Store) Download(ctx context.Context, id string) (Download, error) {
	return readDownload(s.Pool.QueryRow(ctx, downloadByID, id))
}

func (s Store) Downloads(ctx context.Context) ([]Download, error) {
	rows, err := s.Pool.Query(ctx, downloadSelect+" ORDER BY CASE WHEN d."+downloadActive+" THEN 0 ELSE 1 END,d.created_at DESC,d.id LIMIT 100")
	if err != nil {
		return nil, err
	}
	defer rows.Close()
	all := []Download{}
	for rows.Next() {
		d, err := readDownload(rows)
		if err != nil {
			return nil, err
		}
		all = append(all, d)
	}
	return all, rows.Err()
}

func downloadProfile(r DownloadRequest) (string, int64, error) {
	var total int64
	switch {
	case r.Profile == vllm.Profile && r.Revision == vllm.Commit:
		for _, a := range vllm.Artifacts {
			total += a.Size
		}
		return vllm.Revision, total, nil
	case r.Profile == docker.Profile && r.Revision == docker.Manifest:
		blobs, err := docker.ModelBlobs()
		if err != nil {
			return "", 0, err
		}
		for _, b := range blobs {
			total += b.Size
		}
		return docker.Revision, total, nil
	default:
		return "", 0, ErrDownloadRequest
	}
}

func (s Store) RequestDownload(ctx context.Context, r DownloadRequest, key string) (Download, error) {
	if !downloadNode.MatchString(r.Node) || !downloadKey.MatchString(key) {
		return Download{}, ErrDownloadRequest
	}
	revision, total, err := downloadProfile(r)
	if err != nil {
		return Download{}, err
	}
	digest := sha256.Sum256([]byte(r.Node + "\x00" + r.Profile + "\x00" + r.Revision))
	tx, err := s.Pool.Begin(ctx)
	if err != nil {
		return Download{}, err
	}
	defer tx.Rollback(ctx)

	replay := func() (Download, error) {
		var id string
		var bound []byte
		err := tx.QueryRow(ctx, `SELECT download_id::text,digest FROM worker_download_requests WHERE key=$1`, key).Scan(&id, &bound)
		if err != nil {
			return Download{}, err
		}
		if !bytes.Equal(bound, digest[:]) {
			return Download{}, fmt.Errorf("%w: idempotency key already used for a different download", ErrConflict)
		}
		return readDownload(tx.QueryRow(ctx, downloadByID, id))
	}
	if d, err := replay(); !errors.Is(err, pgx.ErrNoRows) {
		return d, err
	}

	var fresh, supported bool
	var workerRevision string
	var disk, missing int64
	err = tx.QueryRow(ctx, `SELECT least(w.sampled_at,n.last_seen)>=clock_timestamp()-interval '30 seconds',
		w.supports_downloads,w.profile_revision,w.available_disk,w.download_bytes
		FROM docker_workers w JOIN nodes n ON n.name=w.node WHERE w.node=$1 FOR UPDATE OF w`, r.Node).
		Scan(&fresh, &supported, &workerRevision, &disk, &missing)
	if errors.Is(err, pgx.ErrNoRows) {
		return Download{}, fmt.Errorf("%w: worker has no managed Docker sample", docker.ErrCapacity)
	}
	if err != nil {
		return Download{}, err
	}
	// A concurrent request for this worker may have bound the key while we waited.
	if d, err := replay(); !errors.Is(err, pgx.ErrNoRows) {
		return d, err
	}
	var id, existingRevision string
	err = tx.QueryRow(ctx, `SELECT id::text,profile_revision FROM worker_downloads WHERE node=$1 AND `+downloadActive, r.Node).Scan(&id, &existingRevision)
	if err == nil && existingRevision != revision {
		return Download{}, fmt.Errorf("%w: worker already has an active download", docker.ErrCapacity)
	}
	if errors.Is(err, pgx.ErrNoRows) {
		switch {
		case !fresh:
			return Download{}, fmt.Errorf("%w: stale worker sample", docker.ErrCapacity)
		case !supported || workerRevision != revision:
			return Download{}, fmt.Errorf("%w: worker does not offer download support for this pinned profile", docker.ErrCapacity)
		case missing > total || missing > disk || disk-missing < docker.DiskMin:
			return Download{}, fmt.Errorf("%w: insufficient free cache disk", docker.ErrCapacity)
		}
		var reserved bool
		if err = tx.QueryRow(ctx, `SELECT EXISTS(SELECT FROM deployments WHERE node=$1 AND state<>'stopped')`, r.Node).Scan(&reserved); err != nil {
			return Download{}, err
		}
		if reserved {
			return Download{}, fmt.Errorf("%w: worker already has a deployment reservation", docker.ErrCapacity)
		}
		if err = recordOperator(ctx, tx); err != nil {
			return Download{}, err
		}
		err = tx.QueryRow(ctx, `INSERT INTO worker_downloads(node,profile,revision,profile_revision,total_bytes)
			VALUES($1,$2,$3,$4,$5) RETURNING id::text`, r.Node, r.Profile, r.Revision, revision, total).Scan(&id)
	}
	if err != nil {
		return Download{}, err
	}
	tag, err := tx.Exec(ctx, `INSERT INTO worker_download_requests(key,digest,download_id)
		VALUES($1,$2,$3) ON CONFLICT(key) DO NOTHING`, key, digest[:], id)
	if err != nil {
		return Download{}, err
	}
	d, err := replay()
	if err != nil || tag.RowsAffected() == 0 {
		return d, err
	}
	return d, tx.Commit(ctx)
}

func (s Store) CancelDownload(ctx context.Context, id string) (Download, error) {
	tx, err := s.Pool.Begin(ctx)
	if err != nil {
		return Download{}, err
	}
	defer tx.Rollback(ctx)
	if err = recordOperator(ctx, tx); err != nil {
		return Download{}, err
	}
	_, err = tx.Exec(ctx, `UPDATE worker_downloads SET state=CASE WHEN state='queued' THEN 'cancelled' ELSE 'cancelling' END,
		updated_at=clock_timestamp() WHERE id=$1 AND state IN ('queued','downloading')`, id)
	if err != nil {
		return Download{}, err
	}
	d, err := readDownload(tx.QueryRow(ctx, downloadByID, id))
	if err != nil {
		return Download{}, err
	}
	return d, tx.Commit(ctx)
}

// Called after locking the worker row. Placement and download admission share that lock.
func syncDownload(ctx context.Context, tx pgx.Tx, r *pb.WorkerSample) (*pb.DesiredDownload, error) {
	if !r.SupportsDownloads {
		return nil, nil
	}
	if report := r.Download; report != nil {
		_, err := tx.Exec(ctx, `UPDATE worker_downloads SET state=$3,detail=$4,
			cached_bytes=least(total_bytes,$5),updated_at=clock_timestamp()
			WHERE node=$1 AND id=$2 AND ((state='downloading' AND $3 IN ('downloading','failed','succeeded')) OR
				(state='cancelling' AND $3='cancelled')) AND ($3<>'succeeded' OR $5=total_bytes)`,
			r.Node, report.Id, report.State, report.Detail, report.VerifiedBytes)
		if err != nil {
			return nil, err
		}
	}
	var d pb.DesiredDownload
	var state string
	err := tx.QueryRow(ctx, `SELECT id::text,profile_revision,state FROM worker_downloads WHERE node=$1 AND `+downloadActive+` FOR UPDATE`, r.Node).
		Scan(&d.Id, &d.ProfileRevision, &state)
	if errors.Is(err, pgx.ErrNoRows) {
		return nil, nil
	}
	if err != nil {
		return nil, err
	}
	d.Cancel = state == "cancelling"
	if state == "queued" {
		_, err = tx.Exec(ctx, `UPDATE worker_downloads SET state='downloading',updated_at=clock_timestamp() WHERE id=$1`, d.Id)
	}
	return &d, err
}
