package docker

import (
	"math"
	"os"
	"path/filepath"
	"testing"

	"github.com/ThomasHeinThura/gridhelm/plugins/engine/vllm"
)

func TestPlacementBoundaries(t *testing.T) {
	const mem = MemoryMin + 512*MiB
	for _, tt := range []struct {
		availableMemory, availableDisk int64
		ok                             bool
	}{
		{mem, DiskMin, true}, {mem - 1, DiskMin, false}, {mem, DiskMin - 1, false}, {0, 0, false},
	} {
		if got := Check(MemoryMin, DiskMin, tt.availableMemory, tt.availableDisk) == nil; got != tt.ok {
			t.Errorf("unexpected decision for %+v", tt)
		}
	}
	if _, err := Bytes(math.MaxInt64); err == nil {
		t.Fatal("accepted overflow")
	}
}

func TestDrainObservations(t *testing.T) {
	for _, tc := range []struct {
		row  string
		busy bool
	}{
		{"0: 00000000:2CAA 00000000:0000 0A", false},
		{"1: 00000000:2CAA 00000001:2345 01", true},
		{"1: 00000000:1234 00000001:2CAA 01", false},
		{"1: 00000000:2CAA 00000001:2345 06", false},
	} {
		if servingConnections(tc.row) != tc.busy {
			t.Fatal(tc.row)
		}
	}
}

func TestVLLMRequiresNativeQualifiedPlatform(t *testing.T) {
	dir := t.TempDir()
	script := `#!/bin/sh
case "$3" in
 image) echo "$TEST_IMAGE_PLATFORM";;
 version) echo "$TEST_DAEMON_PLATFORM";;
 *) exit 1;;
esac
`
	if err := os.WriteFile(filepath.Join(dir, "docker"), []byte(script), 0700); err != nil {
		t.Fatal(err)
	}
	t.Setenv("PATH", dir)
	w := Worker{Revision: vllm.Revision, writable: true}
	for _, tc := range []struct {
		daemon, image string
		ok            bool
	}{
		{"linux/arm64", "linux/arm64", true},
		{"linux/amd64", "linux/arm64", false},
		{"linux/arm64", "linux/amd64", false},
		{"linux/amd64", "linux/amd64", false},
	} {
		t.Setenv("TEST_DAEMON_PLATFORM", tc.daemon)
		t.Setenv("TEST_IMAGE_PLATFORM", tc.image)
		err := w.CheckProfile(t.Context())
		if (err == nil) != tc.ok {
			t.Fatalf("profile for %s/%s: %v", tc.daemon, tc.image, err)
		}
	}
}
