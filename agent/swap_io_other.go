//go:build !linux

package agent

import "github.com/henrygd/beszel/internal/entities/system"

// swapTracker is only implemented on Linux.
type swapTracker struct{}

func (*swapTracker) update(uint16, bool, *system.Stats) {}
