package agent

import (
	"errors"
	"testing"

	"github.com/henrygd/beszel/internal/entities/system"
	"github.com/shirou/gopsutil/v4/mem"
	"github.com/stretchr/testify/assert"
)

func TestUpdateMemoryStatsDarwinSwap(t *testing.T) {
	origVM, origSwap, origOS := memoryVirtualMemory, memorySwapMemory, memoryGOOS
	t.Cleanup(func() { memoryVirtualMemory, memorySwapMemory, memoryGOOS = origVM, origSwap, origOS })
	const gib = uint64(1 << 30)
	memoryVirtualMemory = func() (*mem.VirtualMemoryStat, error) {
		return &mem.VirtualMemoryStat{Total: 16 * gib, Used: 8 * gib}, nil
	}
	memorySwapMemory = func() (*mem.SwapMemoryStat, error) {
		return &mem.SwapMemoryStat{Total: 4 * gib, Free: gib}, nil
	}

	for _, goos := range []string{"darwin", "freebsd", "openbsd", "windows"} {
		memoryGOOS = goos
		var stats system.Stats
		(&Agent{}).updateMemoryStats(&stats)
		assert.Equal(t, [2]uint64{4 * gib, 3 * gib}, stats.SwapBytes, goos)
		assert.Equal(t, float64(4), stats.Swap, goos)
		assert.Equal(t, float64(3), stats.SwapUsed, goos)
		assert.Equal(t, new(75.0), stats.SwapPct, goos)
	}

	// A failed SwapMemory call must not be reported as zero usage.
	memorySwapMemory = func() (*mem.SwapMemoryStat, error) {
		return nil, errors.New("swap unavailable")
	}
	var unavailable system.Stats
	(&Agent{}).updateMemoryStats(&unavailable)
	assert.Nil(t, unavailable.SwapPct)

	// Linux keeps the VirtualMemory values.
	memoryGOOS = "linux"
	stats := system.Stats{}
	(&Agent{}).updateMemoryStats(&stats)
	assert.Zero(t, stats.SwapBytes)
	assert.Equal(t, new(0.0), stats.SwapPct)
}
