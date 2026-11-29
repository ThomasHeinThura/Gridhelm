package store

import (
	"context"
	"crypto/rand"
	"encoding/hex"
	"os"
	"sync"
	"testing"
	"testing/fstest"
	"time"

	"github.com/jackc/pgx/v5/pgxpool"

	"github.com/ThomasHeinThura/gridhelm/migrations"
	agentv1 "github.com/ThomasHeinThura/gridhelm/proto/agent/v1"
)

func testStore(t *testing.T) (Store, context.Context) {
	t.Helper()
	dsn := os.Getenv("GRIDHELM_TEST_DATABASE_URL")
	if dsn == "" {
		t.Skip("set GRIDHELM_TEST_DATABASE_URL to run Postgres integration tests")
	}
	ctx, cancel := context.WithTimeout(context.Background(), 15*time.Second)
	t.Cleanup(cancel)
	config, err := pgxpool.ParseConfig(dsn)
	if err != nil {
		t.Fatal("invalid GRIDHELM_TEST_DATABASE_URL")
	}
	admin, err := pgxpool.NewWithConfig(ctx, config.Copy())
	if err != nil {
		t.Fatal(err)
	}
	t.Cleanup(admin.Close)

	var suffix [8]byte
	rand.Read(suffix[:])
	schema := "gridhelm_test_" + hex.EncodeToString(suffix[:])
	if _, err := admin.Exec(ctx, "CREATE SCHEMA "+schema); err != nil {
		t.Fatal(err)
	}
	t.Cleanup(func() {
		cleanup, cancel := context.WithTimeout(context.Background(), 5*time.Second)
		defer cancel()
		if _, err := admin.Exec(cleanup, "DROP SCHEMA "+schema+" CASCADE"); err != nil {
			t.Error(err)
		}
	})

	config.ConnConfig.RuntimeParams["search_path"] = schema
	pool, err := pgxpool.NewWithConfig(ctx, config)
	if err != nil {
		t.Fatal(err)
	}
	t.Cleanup(pool.Close)
	return Store{Pool: pool}, ctx
}

func TestMigrate(t *testing.T) {
	db, ctx := testStore(t)
	var wg sync.WaitGroup
	for range 2 {
		wg.Go(func() {
			if err := db.Migrate(ctx); err != nil {
				t.Error(err)
			}
		})
	}
	wg.Wait()

	var count int
	err := db.Pool.QueryRow(ctx, "SELECT count(*) FROM schema_migrations WHERE version = 1").Scan(&count)
	if err != nil || count != 1 {
		t.Fatalf("migration 1 count = %d, error = %v", count, err)
	}
	for _, name := range []string{"nodes", "devices", "events", "schema_migrations"} {
		var exists bool
		err := db.Pool.QueryRow(ctx, "SELECT to_regclass($1) IS NOT NULL", name).Scan(&exists)
		if err != nil || !exists {
			t.Fatalf("table %s exists = %t, error = %v", name, exists, err)
		}
	}
}

func TestM0InventoryUpgrade(t *testing.T) {
	db, ctx := testStore(t)
	initial, err := migrations.Files.ReadFile("0001_init.sql")
	if err != nil {
		t.Fatal(err)
	}
	if err := db.migrate(ctx, fstest.MapFS{"0001_init.sql": {Data: initial}}); err != nil {
		t.Fatal(err)
	}
	if _, err := db.Pool.Exec(ctx, `INSERT INTO nodes(name,agent_version,last_seen,status,memory_total,memory_used)
        VALUES ('previous','m0',now(),'online',32,12)`); err != nil {
		t.Fatal(err)
	}
	if err := db.Migrate(ctx); err != nil {
		t.Fatal(err)
	}
	nodes, err := db.ListNodes(ctx)
	if err != nil || len(nodes) != 1 {
		t.Fatalf("upgraded nodes %v: %v", nodes, err)
	}
	node := nodes[0]
	if node.MemoryAvailableBytes != 20 || node.GPUInventorySeenAt != nil || node.GPUCount != nil || node.ExternalModelIDs != nil {
		t.Fatalf("unexpected inventory after upgrade: %+v", node)
	}
}

func TestMigrateRollsBackOnFailure(t *testing.T) {
	db, ctx := testStore(t)
	initial, err := migrations.Files.ReadFile("0001_init.sql")
	if err != nil {
		t.Fatal(err)
	}
	files := fstest.MapFS{
		"0001_init.sql":   {Data: initial},
		"0002_broken.sql": {Data: []byte("SELECT syntax error")},
	}
	if err := db.migrate(ctx, files); err == nil {
		t.Fatal("expected invalid SQL to fail")
	}
	var exists bool
	err = db.Pool.QueryRow(ctx, "SELECT to_regclass('nodes') IS NOT NULL").Scan(&exists)
	if err != nil || exists {
		t.Fatalf("nodes exists after rollback = %t, error = %v", exists, err)
	}
	if err := db.Migrate(ctx); err != nil {
		t.Fatal(err)
	}
}

func TestRecordHeartbeat(t *testing.T) {
	db, ctx := testStore(t)
	if err := db.Migrate(ctx); err != nil {
		t.Fatal(err)
	}
	h := &agentv1.Heartbeat{
		NodeName: "node-1", AgentVersion: "dev", MemoryTotalBytes: 8, MemoryUsedBytes: 4,
		Devices:        []*agentv1.Device{{HardwareId: "gpu-a", Model: "GPU"}},
		ExternalModels: &agentv1.ExternalModels{Ids: []string{"fixture"}},
	}
	if err := db.RecordHeartbeat(ctx, h); err != nil {
		t.Fatal(err)
	}
	original, err := db.ListNodes(ctx)
	if err != nil || len(original) != 1 || original[0].Name != "node-1" || original[0].Status != "online" {
		t.Fatalf("initial list = %v, error = %v", original, err)
	}

	if ids := original[0].ExternalModelIDs; len(ids) != 1 || ids[0] != "fixture" {
		t.Fatalf("unexpected external models %v", ids)
	}
	h.ExternalModels = nil
	h.Devices = nil
	h.GpuInventoryUnavailable = true
	h.MemoryUsedBytes = 5
	if err := db.RecordHeartbeat(ctx, h); err != nil {
		t.Fatal(err)
	}
	observed, err := db.ListNodes(ctx)
	if err != nil || len(observed) != 1 {
		t.Fatalf("list inventory: %v, %v", observed, err)
	}
	n := observed[0]
	if n.ExternalModelIDs != nil || n.MemoryAvailableBytes != 3 || n.GPUCount == nil || *n.GPUCount != 1 || n.GPUInventorySeenAt == nil || original[0].GPUInventorySeenAt == nil || !n.GPUInventorySeenAt.Equal(*original[0].GPUInventorySeenAt) {
		t.Fatalf("failed probe replaced the previous inventory: %+v", n)
	}
	var total, used int64
	var hardwareID string
	var deviceMemory *int64
	err = db.Pool.QueryRow(ctx, `SELECT n.memory_total, n.memory_used, d.hardware_id, d.memory_total
		FROM nodes n JOIN devices d ON d.node_id = n.id WHERE n.name = $1`, h.NodeName).
		Scan(&total, &used, &hardwareID, &deviceMemory)
	if err != nil || total != 8 || used != 5 || hardwareID != "gpu-a" || deviceMemory != nil {
		t.Fatalf("record after failed probe = %d %d %q %v, error = %v", total, used, hardwareID, deviceMemory, err)
	}

	h.GpuInventoryUnavailable = false
	if err := db.RecordHeartbeat(ctx, h); err != nil {
		t.Fatal(err)
	}
	var count int
	err = db.Pool.QueryRow(ctx, "SELECT count(*) FROM devices").Scan(&count)
	if err != nil || count != 0 {
		t.Fatalf("device count after empty inventory = %d, error = %v", count, err)
	}
	nodes, err := db.ListNodes(ctx)
	if err != nil || len(nodes) != 1 || nodes[0].LastSeen.Before(original[0].LastSeen) {
		t.Fatalf("heartbeat upsert = %v, error = %v", nodes, err)
	}

	if _, err := db.Pool.Exec(ctx, "UPDATE nodes SET last_seen = now() - interval '31 seconds'"); err != nil {
		t.Fatal(err)
	}
	nodes, err = db.ListNodes(ctx)
	if err != nil || len(nodes) != 1 || nodes[0].Status != "unknown" {
		t.Fatalf("stale node list = %v, error = %v", nodes, err)
	}
}
