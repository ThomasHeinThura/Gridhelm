package agent

import (
	"context"
	"encoding/csv"
	"errors"
	"fmt"
	"io"
	"log"
	"math"
	"os"
	"os/exec"
	"strconv"
	"strings"
	"time"

	agentv1 "github.com/ThomasHeinThura/gridhelm/proto/agent/v1"
)

const bytesPerKiB = 1024
const bytesPerMiB = 1024 * bytesPerKiB

func sample(ctx context.Context, nodeName, version string) (*agentv1.Heartbeat, error) {
	data, err := os.ReadFile("/proc/meminfo")
	if err != nil {
		return nil, err
	}
	total, used, err := parseMemory(string(data))
	if err != nil {
		return nil, err
	}
	probe, cancel := context.WithTimeout(ctx, 3*time.Second)
	defer cancel()
	devices, err := discoverDevices(probe)
	if err != nil && !errors.Is(err, exec.ErrNotFound) {
		log.Printf("GPU inventory unavailable: %v", err)
	}
	return &agentv1.Heartbeat{
		NodeName:                nodeName,
		Devices:                 devices,
		MemoryTotalBytes:        total,
		MemoryUsedBytes:         used,
		AgentVersion:            version,
		GpuInventoryUnavailable: err != nil,
	}, nil
}

func parseMemory(data string) (total, used int64, err error) {
	values := map[string]int64{}
	for line := range strings.SplitSeq(data, "\n") {
		key, value, ok := strings.Cut(line, ":")
		if !ok || (key != "MemTotal" && key != "MemAvailable") {
			continue
		}
		fields := strings.Fields(value)
		if len(fields) != 2 || fields[1] != "kB" {
			return 0, 0, fmt.Errorf("unexpected unit for %s in /proc/meminfo", key)
		}
		kib, err := strconv.ParseInt(fields[0], 10, 64)
		if err != nil || kib < 0 || kib > math.MaxInt64/bytesPerKiB {
			return 0, 0, fmt.Errorf("invalid %s in /proc/meminfo", key)
		}
		values[key] = kib * bytesPerKiB
	}
	available, found := values["MemAvailable"]
	total = values["MemTotal"]
	if !found || total <= 0 || available > total {
		return 0, 0, errors.New("invalid or missing MemTotal/MemAvailable in /proc/meminfo")
	}
	return total, total - available, nil
}

func discoverDevices(ctx context.Context) ([]*agentv1.Device, error) {
	output, err := exec.CommandContext(ctx, "nvidia-smi",
		"--query-gpu=index,uuid,name,memory.total", "--format=csv,noheader,nounits").Output()
	if err != nil {
		return nil, fmt.Errorf("run nvidia-smi: %w", err)
	}
	return parseDevices(string(output))
}

func parseDevices(output string) ([]*agentv1.Device, error) {
	if strings.TrimSpace(output) == "No devices were found" {
		return nil, nil
	}
	reader := csv.NewReader(strings.NewReader(output))
	reader.FieldsPerRecord = 4
	reader.TrimLeadingSpace = true
	var devices []*agentv1.Device
	for {
		row, err := reader.Read()
		if err == io.EOF {
			return devices, nil
		}
		if err != nil {
			return nil, fmt.Errorf("parse nvidia-smi CSV: %w", err)
		}
		index, err := strconv.ParseInt(strings.TrimSpace(row[0]), 10, 32)
		id, model := strings.TrimSpace(row[1]), strings.TrimSpace(row[2])
		if err != nil || index < 0 || id == "" || model == "" {
			return nil, errors.New("invalid index, UUID or name in nvidia-smi response")
		}
		device := &agentv1.Device{Index: int32(index), HardwareId: id, Model: model}
		memory := strings.TrimSpace(row[3])
		switch memory {
		case "N/A", "[N/A]", "Not Supported", "[Not Supported]":
		default:
			mib, err := strconv.ParseInt(memory, 10, 64)
			if err != nil || mib < 0 || mib > math.MaxInt64/bytesPerMiB {
				return nil, errors.New("invalid GPU memory in nvidia-smi response")
			}
			bytes := mib * bytesPerMiB
			device.MemoryTotalBytes = &bytes
		}
		devices = append(devices, device)
	}
}
