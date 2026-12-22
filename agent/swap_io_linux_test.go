//go:build testing && linux

package agent

import (
	"os"
	"path/filepath"
	"testing"
	"time"

	"github.com/fxamacker/cbor/v2"
	"github.com/henrygd/beszel/internal/entities/system"
	"github.com/stretchr/testify/assert"
	"github.com/stretchr/testify/require"
)

// setupHostSwapFixture points the host's counter file at a fixture.
func setupHostSwapFixture(t *testing.T, vmstat string) {
	t.Helper()
	swapCpuContainerSeams(t)
	origVmstat := procVmstat
	t.Cleanup(func() { procVmstat = origVmstat })
	procVmstat = filepath.Join(t.TempDir(), "vmstat")
	writeCpuFixture(t, procVmstat, vmstat)
}

// rewindSwap moves the last sample of an interval into the past.
func rewindSwap(m *swapTracker, cacheTimeMs uint16, d time.Duration) {
	s := m.prev[cacheTimeMs]
	s.at = s.at.Add(-d)
	m.prev[cacheTimeMs] = s
}

const (
	hostVmstatBefore = "nr_free_pages 1\npswpin 10\npswpout 20\npgmajfault 100\n"
	hostVmstatAfter  = "nr_free_pages 1\npswpin 70\npswpout 20\npgmajfault 220\n"
)

func TestSwapTrackerHost(t *testing.T) {
	setupHostSwapFixture(t, hostVmstatBefore)
	var m swapTracker

	var first system.Stats
	m.update(defaultDataCacheTimeMs, false, &first)
	assert.Equal(t, system.Stats{}, first, "nothing is reported without a baseline")

	rewindSwap(&m, defaultDataCacheTimeMs, time.Minute)
	writeCpuFixture(t, procVmstat, hostVmstatAfter)
	var stats system.Stats
	m.update(defaultDataCacheTimeMs, false, &stats)

	require.NotNil(t, stats.SwapIO)
	// 60 pages over a minute
	assert.InDelta(t, os.Getpagesize(), stats.SwapIO[0], 5)
	assert.Zero(t, stats.SwapIO[1])
}

func TestSwapTrackerZeroIsReported(t *testing.T) {
	setupHostSwapFixture(t, hostVmstatBefore)
	var m swapTracker
	m.update(defaultDataCacheTimeMs, false, &system.Stats{})
	rewindSwap(&m, defaultDataCacheTimeMs, time.Minute)
	var stats, decoded system.Stats
	m.update(defaultDataCacheTimeMs, false, &stats)

	encoded, err := cbor.Marshal(stats)
	require.NoError(t, err)
	require.NoError(t, cbor.Unmarshal(encoded, &decoded))
	assert.Equal(t, &[2]uint64{}, decoded.SwapIO)
}

func TestSwapTrackerMissingCounters(t *testing.T) {
	setupHostSwapFixture(t, "pswpin 1\npgmajfault 1\n")
	var m swapTracker
	m.update(defaultDataCacheTimeMs, false, &system.Stats{})
	rewindSwap(&m, defaultDataCacheTimeMs, time.Minute)
	var stats system.Stats
	m.update(defaultDataCacheTimeMs, false, &stats)
	assert.Nil(t, stats.SwapIO, "swap I/O needs both counters")
}

func TestSwapTrackerCgroup(t *testing.T) {
	for _, tt := range []struct {
		name  string
		force bool
	}{{"lxc", false}, {"USE_CGROUP", true}} {
		t.Run(tt.name, func(t *testing.T) {
			setupHostSwapFixture(t, hostVmstatBefore)
			if !tt.force {
				markLxc(t)
			}
			writeCpuFixture(t, procSelfCgroup, "0::/system.slice/agent.service\n")
			writeCpuFixture(t, cgroupMountinfo, "")
			memoryStat := filepath.Join(cgroupRoot, "memory.stat")
			writeCpuFixture(t, memoryStat, "file 1\npswpin 100\npswpout 200\n")

			var m swapTracker
			m.update(defaultDataCacheTimeMs, tt.force, &system.Stats{})
			rewindSwap(&m, defaultDataCacheTimeMs, time.Minute)
			// swapping elsewhere on the host isn't counted
			writeCpuFixture(t, procVmstat, hostVmstatAfter)
			var stats system.Stats
			m.update(defaultDataCacheTimeMs, tt.force, &stats)
			assert.Equal(t, &[2]uint64{}, stats.SwapIO)

			rewindSwap(&m, defaultDataCacheTimeMs, time.Minute)
			writeCpuFixture(t, memoryStat, "file 1\npswpin 100\npswpout 260\n")
			stats = system.Stats{}
			m.update(defaultDataCacheTimeMs, tt.force, &stats)
			require.NotNil(t, stats.SwapIO)
			assert.InDelta(t, os.Getpagesize(), stats.SwapIO[1], 5)
		})
	}
}

func TestSwapTrackerCgroupOlderKernel(t *testing.T) {
	setupHostSwapFixture(t, hostVmstatBefore)
	writeCpuFixture(t, procSelfCgroup, "0::/system.slice/agent.service\n")
	writeCpuFixture(t, cgroupMountinfo, "")
	writeCpuFixture(t, filepath.Join(cgroupRoot, "memory.stat"), "file 1\nslab_reclaimable 4096\n")

	var m swapTracker
	m.update(defaultDataCacheTimeMs, true, &system.Stats{})
	rewindSwap(&m, defaultDataCacheTimeMs, time.Minute)
	var stats system.Stats
	m.update(defaultDataCacheTimeMs, true, &stats)
	assert.Nil(t, stats.SwapIO, "older kernels have no per-cgroup swap I/O")
}

func TestSwapTrackerRootCgroupUsesHost(t *testing.T) {
	setupHostSwapFixture(t, hostVmstatBefore)
	writeCpuFixture(t, procSelfCgroup, "0::/system.slice/agent.service\n")
	writeCpuFixture(t, cgroupMountinfo, "")
	writeCpuFixture(t, filepath.Join(cgroupRoot, "cgroup.controllers"), "cpu memory\n")
	var m swapTracker
	m.update(defaultDataCacheTimeMs, true, &system.Stats{})
	assert.True(t, m.prev[defaultDataCacheTimeMs].swapIn.ok)
	assert.False(t, m.scoped)
}

func TestSwapCounterDelta(t *testing.T) {
	delta, ok := swapCounter{5, true}.delta(swapCounter{10, true})
	assert.True(t, ok)
	assert.Zero(t, delta, "counter reset yields zero")
	_, ok = swapCounter{5, true}.delta(swapCounter{})
	assert.False(t, ok)
}
