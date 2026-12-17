//go:build !linux

package agent

import "github.com/henrygd/beszel/internal/entities/system"

func canSubtractZfsArc() bool { return true }

func containerMemoryMetrics(uint64, bool) (memoryMetrics, bool) {
	return memoryMetrics{}, false
}

// memTracker is only implemented on Linux.
type memTracker struct{}

func (*memTracker) update(uint16, bool, *system.Stats) {}
