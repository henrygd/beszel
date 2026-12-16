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

// setupHostMemFixtures points the host's counter files at fixtures.
func setupHostMemFixtures(t *testing.T, vmstat, pressure string) {
	t.Helper()
	swapCpuContainerSeams(t)
	origVmstat, origPressure := procVmstat, procMemoryPressure
	t.Cleanup(func() { procVmstat, procMemoryPressure = origVmstat, origPressure })
	dir := t.TempDir()
	procVmstat = filepath.Join(dir, "vmstat")
	procMemoryPressure = filepath.Join(dir, "pressure")
	writeCpuFixture(t, procVmstat, vmstat)
	writeCpuFixture(t, procMemoryPressure, pressure)
}

// rewind moves the last sample of an interval into the past.
func rewind(m *memTracker, cacheTimeMs uint16, d time.Duration) {
	s := m.prev[cacheTimeMs]
	s.at = s.at.Add(-d)
	m.prev[cacheTimeMs] = s
}

const (
	hostVmstatBefore = "nr_free_pages 1\npswpin 10\npswpout 20\npgmajfault 100\noom_kill 1\nunstable 0\n"
	hostVmstatAfter  = "nr_free_pages 1\npswpin 70\npswpout 20\npgmajfault 220\noom_kill 3\nunstable 0\n"
	pressureBefore   = "some avg10=0.00 avg60=0.00 avg300=0.00 total=1000000\nfull avg10=0.00 avg60=0.00 avg300=0.00 total=0\n"
	pressureAfter    = "some avg10=0.00 avg60=0.00 avg300=0.00 total=2500000\nfull avg10=0.00 avg60=0.00 avg300=0.00 total=600000\n"
)

func TestMemTrackerHost(t *testing.T) {
	setupHostMemFixtures(t, hostVmstatBefore, pressureBefore)
	var m memTracker

	var first system.Stats
	m.update(defaultDataCacheTimeMs, false, &first)
	assert.Equal(t, system.Stats{}, first, "nothing is reported without a baseline")

	rewind(&m, defaultDataCacheTimeMs, time.Minute)
	writeCpuFixture(t, procVmstat, hostVmstatAfter)
	writeCpuFixture(t, procMemoryPressure, pressureAfter)
	var stats system.Stats
	m.update(defaultDataCacheTimeMs, false, &stats)

	require.NotNil(t, stats.SwapIO)
	assert.InDelta(t, os.Getpagesize(), stats.SwapIO[0], 5)
	assert.Zero(t, stats.SwapIO[1])
	assert.InDelta(t, 2, *stats.MemMajorFaults, 0.02)
	assert.Equal(t, uint32(2), *stats.MemOomKills)
	assert.InDeltaSlice(t, []float64{2.5, 1}, stats.MemPressure, 0.02)
}

func TestMemTrackerZeroIsReported(t *testing.T) {
	setupHostMemFixtures(t, hostVmstatBefore, pressureBefore)
	var m memTracker
	m.update(defaultDataCacheTimeMs, false, &system.Stats{})
	rewind(&m, defaultDataCacheTimeMs, time.Minute)
	var stats, decoded system.Stats
	m.update(defaultDataCacheTimeMs, false, &stats)

	encoded, err := cbor.Marshal(stats)
	require.NoError(t, err)
	require.NoError(t, cbor.Unmarshal(encoded, &decoded))
	assert.Equal(t, &[2]uint64{}, decoded.SwapIO)
	require.NotNil(t, decoded.MemOomKills)
	assert.Zero(t, *decoded.MemOomKills)
	require.NotNil(t, decoded.MemMajorFaults)
	assert.Zero(t, *decoded.MemMajorFaults)
	assert.Equal(t, []float64{0, 0}, decoded.MemPressure)
	assert.Nil(t, decoded.MemSlab)
}

func TestMemTrackerMissingCounters(t *testing.T) {
	setupHostMemFixtures(t, "pswpin 1\npswpout 1\npgmajfault 1\n", pressureBefore)
	require.NoError(t, os.Remove(procMemoryPressure))
	var m memTracker
	m.update(defaultDataCacheTimeMs, false, &system.Stats{})
	rewind(&m, defaultDataCacheTimeMs, time.Minute)
	var stats system.Stats
	m.update(defaultDataCacheTimeMs, false, &stats)

	assert.NotNil(t, stats.SwapIO)
	assert.NotNil(t, stats.MemMajorFaults)
	assert.Nil(t, stats.MemOomKills)
	assert.Nil(t, stats.MemPressure)
}

func TestMemTrackerStaleBaseline(t *testing.T) {
	setupHostMemFixtures(t, hostVmstatBefore, pressureBefore)
	var m memTracker
	for _, interval := range []uint16{1000, defaultDataCacheTimeMs} {
		m.update(interval, false, &system.Stats{})
		rewind(&m, interval, 6*time.Hour)
	}
	writeCpuFixture(t, procVmstat, hostVmstatAfter)

	var realtime system.Stats
	m.update(1000, false, &realtime)
	assert.Equal(t, system.Stats{}, realtime, "events since the last realtime session aren't current")

	rewind(&m, 1000, time.Second)
	m.update(1000, false, &realtime)
	require.NotNil(t, realtime.MemOomKills)
	assert.Zero(t, *realtime.MemOomKills, "reporting resumes from the new baseline")

	var recorded system.Stats
	m.update(defaultDataCacheTimeMs, false, &recorded)
	assert.Equal(t, uint32(2), *recorded.MemOomKills, "recorded stats keep kills from a hub outage")
}

func TestMemTrackerCgroup(t *testing.T) {
	for _, tt := range []struct {
		name  string
		force bool
	}{{"lxc", false}, {"USE_CGROUP", true}} {
		t.Run(tt.name, func(t *testing.T) {
			setupHostMemFixtures(t, hostVmstatBefore, pressureBefore)
			if !tt.force {
				markLxc(t)
			}
			writeCpuFixture(t, procSelfCgroup, "0::/system.slice/agent.service\n")
			writeCpuFixture(t, cgroupMountinfo, "")
			writeCpuFixture(t, filepath.Join(cgroupRoot, "memory.stat"),
				"file 1\nslab_reclaimable 4096\nslab_unreclaimable 1024\npgmajfault 50\n")
			writeCpuFixture(t, filepath.Join(cgroupRoot, "memory.events"), "oom 9\noom_kill 4\noom_group_kill 0\n")
			writeCpuFixture(t, filepath.Join(cgroupRoot, "memory.pressure"), pressureBefore)

			var m memTracker
			m.update(defaultDataCacheTimeMs, tt.force, &system.Stats{})
			rewind(&m, defaultDataCacheTimeMs, time.Minute)
			// an OOM kill, faults and stalls elsewhere on the host
			writeCpuFixture(t, procVmstat, hostVmstatAfter)
			writeCpuFixture(t, procMemoryPressure, pressureAfter)
			stats := system.Stats{MemSlab: &[2]uint64{1 << 30, 1 << 30}}
			m.update(defaultDataCacheTimeMs, tt.force, &stats)

			assert.Zero(t, *stats.MemOomKills)
			assert.Zero(t, *stats.MemMajorFaults)
			assert.Equal(t, []float64{0, 0}, stats.MemPressure)
			assert.Equal(t, &[2]uint64{4096, 1024}, stats.MemSlab)
			assert.Nil(t, stats.SwapIO, "older kernels have no per-cgroup swap I/O")

			rewind(&m, defaultDataCacheTimeMs, time.Minute)
			writeCpuFixture(t, filepath.Join(cgroupRoot, "memory.events"), "oom 9\noom_kill 5\n")
			m.update(defaultDataCacheTimeMs, tt.force, &stats)
			assert.Equal(t, uint32(1), *stats.MemOomKills)
		})
	}
}

func TestMemTrackerRootCgroupUsesHost(t *testing.T) {
	setupHostMemFixtures(t, hostVmstatBefore, pressureBefore)
	writeCpuFixture(t, procSelfCgroup, "0::/system.slice/agent.service\n")
	writeCpuFixture(t, cgroupMountinfo, "")
	writeCpuFixture(t, filepath.Join(cgroupRoot, "cgroup.controllers"), "cpu memory\n")
	var m memTracker
	m.update(defaultDataCacheTimeMs, true, &system.Stats{})
	assert.True(t, m.prev[defaultDataCacheTimeMs].oomKills.ok)
	assert.False(t, m.scoped)
}

func TestMemCounterDelta(t *testing.T) {
	delta, ok := memCounter{5, true}.delta(memCounter{10, true})
	assert.True(t, ok)
	assert.Zero(t, delta, "counter reset yields zero")
	_, ok = memCounter{5, true}.delta(memCounter{})
	assert.False(t, ok)
}

func TestStallPercent(t *testing.T) {
	assert.Equal(t, 2.5, stallPercent(1_500_000, 60))
	assert.Equal(t, 100.0, stallPercent(70_000_000, 60), "clamped to 100%")
}
