// Package docker implements the local Qwen CPU test profile.
package docker

import (
	"errors"
	"fmt"
	"math"
)

const (
	Profile              = "qwen3:0.6b"
	Image                = "ollama/ollama@sha256:f478761c18fea69b1624e095bce0f8aab06825d09ccabcd0f88828db0df185ce"
	Manifest             = "7df6b6e09427a769808717c0a93cadc4ae99ed4eb8bf5ca557c90846becea435"
	Revision             = Image + "/" + Manifest + "/cpu-v1"
	MiB            int64 = 1 << 20
	MemoryMin            = 2048 * MiB
	DiskMin              = 256 * MiB
	MemoryHeadroom       = 512 * MiB
)

var ErrCapacity = errors.New("placement rejected")

func Check(memory, disk, availableMemory, availableDisk int64) error {
	if memory < MemoryMin || disk < DiskMin {
		return fmt.Errorf("%w: profile requires at least %d MiB memory and %d MiB disk", ErrCapacity, MemoryMin/MiB, DiskMin/MiB)
	}
	if availableMemory < MemoryHeadroom || memory > availableMemory-MemoryHeadroom {
		return fmt.Errorf("%w: need %d memory bytes plus 512 MiB host headroom, available %d", ErrCapacity, memory, availableMemory)
	}
	if disk > availableDisk {
		return fmt.Errorf("%w: need %d free cache bytes, available %d", ErrCapacity, disk, availableDisk)
	}
	return nil
}

func Bytes(mib int64) (int64, error) {
	if mib <= 0 || mib > math.MaxInt64/MiB {
		return 0, errors.New("size must be a positive MiB value within int64 range")
	}
	return mib * MiB, nil
}
