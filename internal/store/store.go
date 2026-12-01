package store

import (
	"context"
	"fmt"
	"io/fs"
	"strconv"
	"strings"
	"time"

	"github.com/jackc/pgx/v5/pgxpool"

	"github.com/ThomasHeinThura/gridhelm/internal/dataset"
	"github.com/ThomasHeinThura/gridhelm/migrations"
	agentv1 "github.com/ThomasHeinThura/gridhelm/proto/agent/v1"
)

type Store struct {
	Pool              *pgxpool.Pool
	TrainingArtifacts *dataset.Artifacts
}

type Node struct {
	Name                    string     `json:"name"`
	LastSeen                time.Time  `json:"last_seen"`
	Status                  string     `json:"status"`
	MemoryTotalBytes        int64      `json:"memory_total_bytes"`
	MemoryAvailableBytes    int64      `json:"memory_available_bytes"`
	GPUInventorySeenAt      *time.Time `json:"gpu_inventory_seen_at"`
	ExternalModelIDs        []string   `json:"external_model_ids"`
	CacheDiskAvailableBytes *int64     `json:"cache_disk_available_bytes,omitempty"`
	DockerSampledAt         *time.Time `json:"docker_sampled_at,omitempty"`
	GPUCount                *int       `json:"gpu_count"`
}

func (s Store) Migrate(ctx context.Context) error {
	return s.migrate(ctx, migrations.Files)
}

func (s Store) migrate(ctx context.Context, files fs.FS) error {
	names, err := fs.Glob(files, "*.sql")
	if err != nil {
		return err
	}
	tx, err := s.Pool.Begin(ctx)
	if err != nil {
		return err
	}
	defer tx.Rollback(ctx)
	if _, err := tx.Exec(ctx, "SELECT pg_advisory_xact_lock(hashtext('gridhelm.schema_migrations'))"); err != nil {
		return err
	}

	var hasHistory bool
	if err := tx.QueryRow(ctx, "SELECT to_regclass('schema_migrations') IS NOT NULL").Scan(&hasHistory); err != nil {
		return err
	}
	previous := 0
	for _, name := range names {
		prefix, _, ok := strings.Cut(name, "_")
		version, err := strconv.Atoi(prefix)
		if err != nil || !ok || version <= previous {
			return fmt.Errorf("invalid migration order or filename %q", name)
		}
		previous = version
		if hasHistory {
			var applied bool
			err := tx.QueryRow(ctx, "SELECT EXISTS (SELECT 1 FROM schema_migrations WHERE version = $1)", version).Scan(&applied)
			if err != nil {
				return err
			}
			if applied {
				continue
			}
		}

		body, err := fs.ReadFile(files, name)
		if err != nil {
			return err
		}
		if _, err := tx.Exec(ctx, string(body)); err != nil {
			return fmt.Errorf("apply migration %s: %w", name, err)
		}
		if _, err := tx.Exec(ctx, "INSERT INTO schema_migrations (version) VALUES ($1)", version); err != nil {
			return fmt.Errorf("record migration %s: %w", name, err)
		}
		hasHistory = true
	}
	return tx.Commit(ctx)
}

func (s Store) RecordHeartbeat(ctx context.Context, heartbeat *agentv1.Heartbeat) error {
	tx, err := s.Pool.Begin(ctx)
	if err != nil {
		return err
	}
	defer tx.Rollback(ctx)

	var modelIDs []string
	if heartbeat.ExternalModels != nil {
		modelIDs = append([]string{}, heartbeat.ExternalModels.Ids...)
	}
	var nodeID int64
	err = tx.QueryRow(ctx, `
		INSERT INTO nodes (name, agent_version, last_seen, status, memory_total, memory_used, gpu_inventory_seen_at, external_model_ids)
		VALUES ($1, $2, statement_timestamp(), 'online', $3, $4, CASE WHEN $5 THEN NULL ELSE statement_timestamp() END, $6)
		ON CONFLICT (name) DO UPDATE SET agent_version = excluded.agent_version, last_seen = excluded.last_seen,
			gpu_inventory_seen_at = coalesce(excluded.gpu_inventory_seen_at, nodes.gpu_inventory_seen_at),
			external_model_ids = excluded.external_model_ids, status = excluded.status, memory_total = excluded.memory_total, memory_used = excluded.memory_used
		RETURNING id`, heartbeat.NodeName, heartbeat.AgentVersion, heartbeat.MemoryTotalBytes, heartbeat.MemoryUsedBytes, heartbeat.GpuInventoryUnavailable, modelIDs).Scan(&nodeID)
	if err != nil {
		return err
	}
	if heartbeat.GpuInventoryUnavailable {
		return tx.Commit(ctx)
	}

	hardwareIDs := make([]string, 0, len(heartbeat.Devices))
	for _, device := range heartbeat.Devices {
		_, err := tx.Exec(ctx, `
			INSERT INTO devices (node_id, hardware_id, device_index, model, memory_total)
			VALUES ($1, $2, $3, $4, $5)
			ON CONFLICT (node_id, hardware_id) DO UPDATE SET device_index = excluded.device_index,
				model = excluded.model, memory_total = excluded.memory_total`,
			nodeID, device.HardwareId, device.Index, device.Model, device.MemoryTotalBytes)
		if err != nil {
			return err
		}
		hardwareIDs = append(hardwareIDs, device.HardwareId)
	}
	if _, err := tx.Exec(ctx, "DELETE FROM devices WHERE node_id = $1 AND NOT (hardware_id = ANY($2))", nodeID, hardwareIDs); err != nil {
		return err
	}
	return tx.Commit(ctx)
}

func (s Store) ListNodes(ctx context.Context) ([]Node, error) {
	rows, err := s.Pool.Query(ctx, `
		SELECT name, last_seen, CASE WHEN last_seen <= now() - interval '30 seconds' THEN 'unknown' ELSE status END,
			memory_total, memory_total - memory_used, gpu_inventory_seen_at, external_model_ids,
			CASE WHEN gpu_inventory_seen_at IS NOT NULL THEN (SELECT count(*) FROM devices WHERE node_id = nodes.id) END, w.available_disk, w.sampled_at
		FROM nodes LEFT JOIN docker_workers w ON w.node=nodes.name ORDER BY name`)
	if err != nil {
		return nil, err
	}
	defer rows.Close()
	nodes := []Node{}
	for rows.Next() {
		var node Node
		if err := rows.Scan(&node.Name, &node.LastSeen, &node.Status, &node.MemoryTotalBytes, &node.MemoryAvailableBytes, &node.GPUInventorySeenAt, &node.ExternalModelIDs, &node.GPUCount, &node.CacheDiskAvailableBytes, &node.DockerSampledAt); err != nil {
			return nil, err
		}
		nodes = append(nodes, node)
	}
	return nodes, rows.Err()
}
