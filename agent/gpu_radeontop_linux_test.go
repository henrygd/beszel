//go:build linux

package agent

import (
	"os"
	"path/filepath"
	"testing"
	"time"

	"github.com/henrygd/beszel/internal/entities/system"
	"github.com/stretchr/testify/assert"
	"github.com/stretchr/testify/require"
)

// writeFakeAmdCard builds a minimal AMD card in a temp sysfs tree whose gpu_busy_percent reads 100.
func writeFakeAmdCard(t *testing.T) string {
	t.Helper()
	cardPath := filepath.Join(t.TempDir(), "card0")
	devicePath := filepath.Join(cardPath, "device")
	require.NoError(t, os.MkdirAll(devicePath, 0o755))
	for name, content := range map[string]string{
		"vendor":              "0x1002",
		"device":              "0x15dd",
		"revision":            "0x81",
		"gpu_busy_percent":    "100",
		"mem_info_vram_used":  "16000000",
		"mem_info_vram_total": "67108864",
	} {
		require.NoError(t, os.WriteFile(filepath.Join(devicePath, name), []byte(content), 0o644))
	}
	cacheAmdgpuName("15dd", "81", "AMD Radeon Vega 8", true)
	return cardPath
}

// TestUpdateAmdGpuDataWithUsageSource pins that an override replaces the sysfs utilization
// and that an unavailable override leaves usage out while keeping the other metrics.
func TestUpdateAmdGpuDataWithUsageSource(t *testing.T) {
	t.Run("override wins over sysfs", func(t *testing.T) {
		cardPath := writeFakeAmdCard(t)
		gm := &GPUManager{GpuDataMap: make(map[string]*system.GPUData)}
		require.True(t, gm.updateAmdGpuDataWith(cardPath, func() (float64, bool) { return 3.5, true }))
		gpu := gm.GpuDataMap["card0"]
		assert.Equal(t, 3.5, gpu.Usage)
		assert.Equal(t, 1.0, gpu.Count)
	})
	t.Run("unavailable override skips usage only", func(t *testing.T) {
		cardPath := writeFakeAmdCard(t)
		gm := &GPUManager{GpuDataMap: make(map[string]*system.GPUData)}
		require.True(t, gm.updateAmdGpuDataWith(cardPath, func() (float64, bool) { return 0, false }))
		gpu := gm.GpuDataMap["card0"]
		assert.Equal(t, 0.0, gpu.Usage, "the sysfs value of 100 must not leak in")
		assert.NotZero(t, gpu.MemoryUsed)
	})
	t.Run("nil source keeps the sysfs behaviour", func(t *testing.T) {
		cardPath := writeFakeAmdCard(t)
		gm := &GPUManager{GpuDataMap: make(map[string]*system.GPUData)}
		require.True(t, gm.updateAmdGpuData(cardPath))
		assert.Equal(t, 100.0, gm.GpuDataMap["card0"].Usage)
	})
}

// TestRadeontopUsageFreshness pins that a sample is reported only while it is fresh.
func TestRadeontopUsageFreshness(t *testing.T) {
	u := &radeontopUsage{}
	_, ok := u.get()
	assert.False(t, ok, "no sample yet")
	u.set(12)
	v, ok := u.get()
	assert.True(t, ok)
	assert.Equal(t, 12.0, v)
	u.mu.Lock()
	u.at = time.Now().Add(-2 * radeontopStaleAfter)
	u.mu.Unlock()
	_, ok = u.get()
	assert.False(t, ok, "stale sample must not be reported")
}

// TestAmdCardPciBus pins the bus extraction from a PCI-addressed device symlink.
func TestAmdCardPciBus(t *testing.T) {
	root := t.TempDir()
	pci := filepath.Join(root, "devices", "pci0000:00", "0000:04:00.0")
	require.NoError(t, os.MkdirAll(pci, 0o755))
	cardPath := filepath.Join(root, "card0")
	require.NoError(t, os.MkdirAll(cardPath, 0o755))
	require.NoError(t, os.Symlink(pci, filepath.Join(cardPath, "device")))

	bus, ok := amdCardPciBus(cardPath)
	assert.True(t, ok)
	assert.Equal(t, "04", bus)

	_, ok = amdCardPciBus(filepath.Join(root, "missing"))
	assert.False(t, ok)
}
