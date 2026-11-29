package store

import (
	"context"
	"crypto/rand"
	"encoding/hex"
	"errors"
	"fmt"
	"regexp"

	"github.com/ThomasHeinThura/gridhelm/plugins/engine/vllm"
	"github.com/ThomasHeinThura/gridhelm/plugins/runtime/docker"
	pb "github.com/ThomasHeinThura/gridhelm/proto/agent/v1"
	"github.com/jackc/pgx/v5"
)

var ErrConflict = errors.New("deployment conflict")
var DeploymentName = regexp.MustCompile(`^[a-z][a-z0-9-]{0,62}$`)

type DeployRequest struct {
	Name           string `json:"name"`
	Node           string `json:"node"`
	Profile        string `json:"profile"`
	Memory         int64  `json:"memory_bytes"`
	Disk           int64  `json:"disk_bytes"`
	Mode           string `json:"mode,omitempty"`
	IdleSeconds    int    `json:"idle_seconds,omitempty"`
	QueueLimit     int    `json:"queue_limit,omitempty"`
	StartupSeconds int    `json:"startup_seconds,omitempty"`
	DownloadID     string `json:"download_id,omitempty"`
}
type Deployment struct {
	DeployRequest
	Revision        string `json:"profile_revision"`
	AvailableMemory *int64 `json:"available_memory_bytes,omitempty"`
	DownloadBytes   *int64 `json:"download_bytes,omitempty"`
	AvailableDisk   *int64 `json:"available_disk_bytes,omitempty"`
	ID              string `json:"id,omitempty"`
	State           string `json:"state"`
	Detail          string `json:"detail,omitempty"`
	Endpoint        string `json:"endpoint,omitempty"`
	Generation      int64  `json:"generation"`
	ProxyEndpoint   string `json:"proxy_endpoint,omitempty"`
}

const deploymentSelect = `SELECT d.id::text,d.name,d.node,d.memory_bytes,d.disk_bytes,d.profile_revision,
 CASE WHEN d.state <> 'stopped' AND w.sampled_at < now()-interval '30 seconds' THEN 'unknown' ELSE d.state END,
 d.detail,CASE WHEN d.state='ready' AND w.sampled_at >= now()-interval '30 seconds' THEN
 CASE WHEN d.mode='on-demand' THEN w.proxy_endpoint||'/deployments/'||d.id::text ELSE d.endpoint END ELSE '' END,
 d.mode,d.idle_seconds,d.queue_limit,d.startup_seconds,d.generation,
 CASE WHEN d.mode='on-demand' AND NOT d.stopping AND w.sampled_at>=now()-interval '30 seconds' THEN w.proxy_endpoint||'/deployments/'||d.id::text ELSE '' END,
 COALESCE(d.download_id::text,'')
 FROM deployments d JOIN docker_workers w ON w.node=d.node`

const deploymentByName = deploymentSelect + " WHERE d.name=$1"

func readDeployment(row pgx.Row) (Deployment, error) {
	d := Deployment{}
	d.Profile = docker.Profile
	err := row.Scan(&d.ID, &d.Name, &d.Node, &d.Memory, &d.Disk, &d.Revision, &d.State, &d.Detail, &d.Endpoint, &d.Mode, &d.IdleSeconds, &d.QueueLimit, &d.StartupSeconds, &d.Generation, &d.ProxyEndpoint, &d.DownloadID)
	if d.Revision == vllm.Revision {
		d.Profile = vllm.Profile
	}
	return d, err
}

func (s Store) Status(ctx context.Context, name string) (Deployment, error) {
	return readDeployment(s.Pool.QueryRow(ctx, deploymentByName, name))
}

// ActiveDeployments includes outstanding reservations while a worker is disconnected.
func (s Store) ActiveDeployments(ctx context.Context, node string) ([]Deployment, error) {
	rows, err := s.Pool.Query(ctx, deploymentSelect+" WHERE d.node=$1 AND d.state <> 'stopped' ORDER BY d.name", node)
	if err != nil {
		return nil, err
	}
	defer rows.Close()
	deployments := []Deployment{}
	for rows.Next() {
		d, err := readDeployment(rows)
		if err != nil {
			return nil, err
		}
		deployments = append(deployments, d)
	}
	return deployments, rows.Err()
}

func (s Store) Place(ctx context.Context, r DeployRequest, preview bool) (Deployment, error) {
	input := r
	if err := normalizePolicy(&r); err != nil {
		return Deployment{}, err
	}
	result := Deployment{DeployRequest: r, Revision: docker.Revision, State: "eligible"}
	if r.Profile == vllm.Profile {
		result.Revision = vllm.Revision
		if r.Memory < vllm.MemoryMin {
			return result, fmt.Errorf("%w: vLLM needs 6144 MiB memory", docker.ErrCapacity)
		}
	}
	if !DeploymentName.MatchString(r.Name) || r.Node == "" || (r.Profile != docker.Profile && r.Profile != vllm.Profile) {
		return result, fmt.Errorf("%w: invalid name, node or unsupported profile", ErrConflict)
	}
	if r.DownloadID != "" && !DownloadID.MatchString(r.DownloadID) {
		return result, fmt.Errorf("%w: invalid download ID", ErrConflict)
	}
	tx, err := s.Pool.Begin(ctx)
	if err != nil {
		return result, err
	}
	defer tx.Rollback(ctx)
	var mem, disk, download int64
	var fresh, cacheComplete bool
	var workerRevision, activationEndpoint string
	err = tx.QueryRow(ctx, `SELECT available_memory, available_disk,download_bytes, least(sampled_at, n.last_seen) >= clock_timestamp()-interval '30 seconds', profile_revision,activation_endpoint,cache_complete
        FROM docker_workers w JOIN nodes n ON n.name=w.node WHERE w.node=$1 FOR UPDATE OF w`, r.Node).Scan(&mem, &disk, &download, &fresh, &workerRevision, &activationEndpoint, &cacheComplete)
	if errors.Is(err, pgx.ErrNoRows) {
		return result, fmt.Errorf("%w: node has no managed Docker sample", docker.ErrCapacity)
	}
	if err != nil {
		return result, err
	}
	existing, err := readDeployment(tx.QueryRow(ctx, deploymentByName, r.Name))
	if err == nil {
		// An immutable deployment keeps the defaults resolved on its first submission.
		if input.IdleSeconds == 0 {
			r.IdleSeconds = existing.IdleSeconds
		}
		if input.QueueLimit == 0 {
			r.QueueLimit = existing.QueueLimit
		}
		if input.StartupSeconds == 0 {
			r.StartupSeconds = existing.StartupSeconds
		}
		if existing.DeployRequest == r && !preview {
			return existing, nil
		}
		return result, fmt.Errorf("%w: deployment name already used", ErrConflict)
	}
	if !errors.Is(err, pgx.ErrNoRows) {
		return result, err
	}
	if !fresh {
		return result, fmt.Errorf("%w: stale worker sample", docker.ErrCapacity)
	}
	if r.Mode == "on-demand" && activationEndpoint == "" {
		return result, fmt.Errorf("%w: worker activation proxy unavailable", docker.ErrCapacity)
	}
	if r.DownloadID != "" {
		var node, revision, state string
		err = tx.QueryRow(ctx, `SELECT node,profile_revision,state FROM worker_downloads WHERE id=$1`, r.DownloadID).
			Scan(&node, &revision, &state)
		switch {
		case errors.Is(err, pgx.ErrNoRows):
			return result, fmt.Errorf("%w: download not found", docker.ErrCapacity)
		case err != nil:
			return result, err
		case node != r.Node:
			return result, fmt.Errorf("%w: download belongs to a different worker", docker.ErrCapacity)
		case revision != result.Revision:
			return result, fmt.Errorf("%w: download belongs to a different pinned profile", docker.ErrCapacity)
		case state != "succeeded":
			return result, fmt.Errorf("%w: download has not verified its artifacts", docker.ErrCapacity)
		case !cacheComplete || download != 0:
			return result, fmt.Errorf("%w: worker no longer reports a complete cache", docker.ErrCapacity)
		}
	}
	if workerRevision != result.Revision {
		return result, fmt.Errorf("%w: worker image or cache failed profile preflight", docker.ErrCapacity)
	}
	if err := docker.Check(r.Memory, r.Disk, mem, disk-download); err != nil {
		return result, err
	}
	var occupied bool
	if err := tx.QueryRow(ctx, `SELECT EXISTS(SELECT FROM deployments WHERE node=$1 AND state <> 'stopped')
		OR EXISTS(SELECT FROM worker_downloads WHERE node=$1 AND `+downloadActive+`)`, r.Node).Scan(&occupied); err != nil {
		return result, err
	}
	if occupied {
		return result, fmt.Errorf("%w: node already reserved", docker.ErrCapacity)
	}
	if preview {
		result.AvailableMemory = &mem
		result.AvailableDisk = &disk
		result.DownloadBytes = &download
		return result, nil
	}
	if err := recordOperator(ctx, tx); err != nil {
		return result, err
	}
	result.State = "pending"
	if r.Mode == "on-demand" {
		result.State = "idle"
	}
	var secret [32]byte
	rand.Read(secret[:])
	err = tx.QueryRow(ctx, `INSERT INTO deployments(name,node,memory_bytes,disk_bytes,profile_revision,mode,idle_seconds,queue_limit,startup_seconds,active,state,activation_key,download_id) VALUES($1,$2,$3,$4,$5,$6,$7,$8,$9,$10,$11,$12,NULLIF($13,'')::uuid) ON CONFLICT DO NOTHING RETURNING id::text`, r.Name, r.Node, r.Memory, r.Disk, result.Revision, r.Mode, r.IdleSeconds, r.QueueLimit, r.StartupSeconds, r.Mode != "on-demand", result.State, hex.EncodeToString(secret[:]), r.DownloadID).Scan(&result.ID)
	if errors.Is(err, pgx.ErrNoRows) {
		return result, ErrConflict
	}
	if err != nil {
		return result, err
	}
	return result, tx.Commit(ctx)
}

func (s Store) Stop(ctx context.Context, name string) (Deployment, error) {
	tx, err := s.Pool.Begin(ctx)
	if err != nil {
		return Deployment{}, err
	}
	defer tx.Rollback(ctx)
	var id string
	if err := tx.QueryRow(ctx, "SELECT id::text FROM deployments WHERE name=$1 FOR UPDATE", name).Scan(&id); err != nil {
		return Deployment{}, err
	}
	var routed, draining bool
	if err := tx.QueryRow(ctx, `SELECT EXISTS(SELECT FROM local_routes WHERE (deployment_id=$1 OR verified_id=$1) AND state<>'removed'),
 EXISTS(SELECT FROM route_revisions WHERE previous_id=$1 AND verified_at>clock_timestamp()-interval '30 seconds')`, id).Scan(&routed, &draining); err != nil {
		return Deployment{}, err
	}
	if routed {
		return Deployment{}, fmt.Errorf("%w: remove gateway routes before stopping the deployment", ErrConflict)
	}
	if draining {
		return Deployment{}, fmt.Errorf("%w: the 30-second route drain period is still active", ErrConflict)
	}
	if err := recordOperator(ctx, tx); err != nil {
		return Deployment{}, err
	}
	if _, err = tx.Exec(ctx, `UPDATE deployments SET stopping=true,state='stopping',endpoint='',detail='',generation=generation+CASE WHEN mode='on-demand' THEN 1 ELSE 0 END WHERE id=$1 AND NOT stopping`, id); err != nil {
		return Deployment{}, err
	}
	if err := tx.Commit(ctx); err != nil {
		return Deployment{}, err
	}
	return s.Status(ctx, name)
}

func (s Store) SyncDocker(ctx context.Context, r *pb.WorkerSample) (*pb.DesiredContainer, error) {
	tx, err := s.Pool.Begin(ctx)
	if err != nil {
		return nil, err
	}
	defer tx.Rollback(ctx)
	_, err = tx.Exec(ctx, `INSERT INTO docker_workers(node,sampled_at,available_memory,available_disk,profile_revision,download_bytes,activation_endpoint,proxy_endpoint,supports_downloads,cache_complete) VALUES($1,clock_timestamp(),$2,$3,$4,$5,$6,$7,$8,$9)
 ON CONFLICT(node) DO UPDATE SET sampled_at=clock_timestamp(),available_memory=excluded.available_memory,available_disk=excluded.available_disk,profile_revision=excluded.profile_revision,download_bytes=excluded.download_bytes,activation_endpoint=excluded.activation_endpoint,proxy_endpoint=excluded.proxy_endpoint,supports_downloads=excluded.supports_downloads,cache_complete=excluded.cache_complete`, r.Node, r.AvailableMemory, r.AvailableDisk, r.ProfileRevision, r.DownloadBytes, r.ActivationEndpoint, r.ProxyEndpoint, r.SupportsDownloads, r.GetCacheComplete())
	if err != nil {
		return nil, err
	}
	if r.DeploymentId != "" {
		_, err = tx.Exec(ctx, `UPDATE deployments SET state=$1,detail=$2,endpoint=$3,active=CASE WHEN mode='on-demand' AND $1='idle' THEN false ELSE active END WHERE id=$4 AND node=$5 AND stopping=$6 AND state <> 'stopped' AND generation=$7`, r.State, r.Detail, r.Endpoint, r.DeploymentId, r.Node, r.Stopping, r.Generation)
		if err != nil {
			return nil, err
		}
	}
	desired := &pb.DesiredContainer{}
	err = tx.QueryRow(ctx, `SELECT id::text,stopping,memory_bytes,disk_bytes,profile_revision, EXISTS(SELECT FROM route_revisions WHERE previous_id=d.id),mode,idle_seconds,queue_limit,startup_seconds,active,generation,activation_key,download_id IS NOT NULL FROM deployments d WHERE node=$1 AND state <> 'stopped'`, r.Node).Scan(&desired.Id, &desired.Stop, &desired.MemoryBytes, &desired.DiskBytes, &desired.ProfileRevision, &desired.Drain, &desired.Mode, &desired.IdleSeconds, &desired.QueueLimit, &desired.StartupSeconds, &desired.Active, &desired.Generation, &desired.ActivationKey, &desired.CacheOnly)
	if err != nil && !errors.Is(err, pgx.ErrNoRows) {
		return nil, err
	}
	if desired.CacheOnly && !desired.Stop && r.CacheComplete == nil {
		desired = &pb.DesiredContainer{}
	}
	desired.Download, err = syncDownload(ctx, tx, r)
	if err != nil {
		return nil, err
	}
	return desired, tx.Commit(ctx)
}
