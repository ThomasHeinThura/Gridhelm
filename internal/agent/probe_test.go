package agent

import (
	"os"
	"path/filepath"
	"testing"
)

func TestParseMemory(t *testing.T) {
	total, used, err := parseMemory("MemTotal: 65536 kB\nMemFree: 4 kB\nMemAvailable: 32768 kB\n")
	if err != nil || total != 64*bytesPerMiB || used != 32*bytesPerMiB {
		t.Fatalf("total = %d, used = %d, error = %v", total, used, err)
	}
	if _, _, err := parseMemory("MemTotal: 65536 kB\n"); err == nil {
		t.Fatal("missing MemAvailable accepted")
	}
}

func TestDiscoverDevices(t *testing.T) {
	dir := t.TempDir()
	t.Setenv("PATH", dir)
	devices, err := discoverDevices(t.Context())
	if err == nil || len(devices) != 0 {
		t.Fatalf("devices with no nvidia-smi = %v, error = %v", devices, err)
	}

	probe := filepath.Join(dir, "nvidia-smi")
	if err := os.WriteFile(probe, []byte("#!/bin/sh\necho 'No devices were found'\n"), 0700); err != nil {
		t.Fatal(err)
	}
	devices, err = discoverDevices(t.Context())
	if err != nil || len(devices) != 0 {
		t.Fatalf("empty device probe = %v, error = %v", devices, err)
	}
	if err := os.WriteFile(probe, []byte("#!/bin/sh\nprintf '%s\\n' '0, GPU-1, NVIDIA GB10, [N/A]' '1, GPU-2, NVIDIA Test, 8192'\n"), 0700); err != nil {
		t.Fatal(err)
	}
	devices, err = discoverDevices(t.Context())
	if err != nil || len(devices) != 2 || devices[0].HardwareId != "GPU-1" || devices[0].MemoryTotalBytes != nil ||
		devices[1].Index != 1 || devices[1].GetMemoryTotalBytes() != 8192*bytesPerMiB {
		t.Fatalf("devices = %v, error = %v", devices, err)
	}

	if _, err := parseDevices("0, GPU-1, NVIDIA Test, -1"); err == nil {
		t.Fatal("invalid device memory accepted")
	}
}
