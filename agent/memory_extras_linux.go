//go:build linux

package agent

import (
	"bufio"
	"bytes"
	"math"
	"os"
	"path/filepath"
	"strconv"
	"strings"
	"time"

	"github.com/henrygd/beszel/agent/utils"
	"github.com/henrygd/beszel/internal/entities/system"
)

// File paths are variables so tests can point them at fixtures.
var (
	procVmstat         = "/proc/vmstat"
	procMemoryPressure = "/proc/pressure/memory"
)

// memStaleIntervals is how many missed intervals make a realtime baseline stale.
const memStaleIntervals = 10

// memCounter is a cumulative kernel counter. ok is false if the kernel doesn't expose it.
type memCounter struct {
	value uint64
	ok    bool
}

// delta returns the increase since prev, or 0 if the counter went backwards.
// It returns false if either reading is missing.
func (c memCounter) delta(prev memCounter) (uint64, bool) {
	if !c.ok || !prev.ok {
		return 0, false
	}
	return saturatingSub(c.value, prev.value), true
}

// memSample is one read of the cumulative memory counters.
type memSample struct {
	swapIn, swapOut      memCounter // pages
	majorFaults          memCounter
	oomKills             memCounter
	stallSome, stallFull memCounter // microseconds
	at                   time.Time
}

// memTracker derives swap I/O, major faults, OOM kills and memory pressure
// from cumulative kernel counters.
type memTracker struct {
	prev      map[uint16]memSample // last sample per cache interval
	resolved  bool                 // whether scoped and cgroupDir are set
	scoped    bool                 // read the container's cgroup instead of the host's counters
	cgroupDir string               // empty if scoped but not in the cgroup v2 hierarchy
}

// update sets the memory metrics that the kernel reports. Others stay nil, so
// the hub can tell them apart from zero.
func (m *memTracker) update(cacheTimeMs uint16, forceUseCgroup bool, stats *system.Stats) {
	if !m.resolved {
		m.resolve(forceUseCgroup)
	}

	var cur memSample
	if m.scoped {
		// /proc/meminfo may hold the host's slab, so only use the cgroup's
		cur, stats.MemSlab = readCgroupMemSample(m.cgroupDir)
	} else {
		cur = readHostMemSample()
	}
	cur.at = time.Now()

	prev, ok := m.prev[cacheTimeMs]
	if m.prev == nil {
		m.prev = make(map[uint16]memSample)
	}
	m.prev[cacheTimeMs] = cur

	elapsed := cur.at.Sub(prev.at)
	if !ok || elapsed <= 0 {
		return
	}
	// Realtime intervals are only sampled while someone is watching. Start over
	// after a break, so that older events aren't reported as current. The default
	// interval keeps them, because it is what gets recorded.
	interval := time.Duration(cacheTimeMs) * time.Millisecond
	if cacheTimeMs != defaultDataCacheTimeMs && elapsed > memStaleIntervals*interval {
		return
	}
	cur.setStats(prev, elapsed.Seconds(), stats)
}

// setStats stores the change since prev in stats.
func (s memSample) setStats(prev memSample, seconds float64, stats *system.Stats) {
	swapIn, okIn := s.swapIn.delta(prev.swapIn)
	swapOut, okOut := s.swapOut.delta(prev.swapOut)
	if okIn && okOut {
		bytesPerPage := float64(os.Getpagesize())
		stats.SwapIO = &[2]uint64{
			uint64(math.Round(float64(swapIn) * bytesPerPage / seconds)),
			uint64(math.Round(float64(swapOut) * bytesPerPage / seconds)),
		}
	}
	if faults, ok := s.majorFaults.delta(prev.majorFaults); ok {
		rate := utils.TwoDecimals(float64(faults) / seconds)
		stats.MemMajorFaults = &rate
	}
	if kills, ok := s.oomKills.delta(prev.oomKills); ok {
		count := uint32(kills)
		stats.MemOomKills = &count
	}
	some, okSome := s.stallSome.delta(prev.stallSome)
	full, okFull := s.stallFull.delta(prev.stallFull)
	if okSome && okFull {
		stats.MemPressure = []float64{stallPercent(some, seconds), stallPercent(full, seconds)}
	}
}

// resolve picks the source of the counters. /proc/vmstat and /proc/pressure are
// host-wide even inside a container, so use the cgroup in the same cases as the
// CPU metrics. The root cgroup covers the whole host and lacks some of the
// files, so the host's counters are used there.
func (m *memTracker) resolve(forceUseCgroup bool) {
	m.resolved = true
	m.scoped = useCgroup(forceUseCgroup) && !inRootCgroupV2()
	if m.scoped {
		m.cgroupDir, _ = cgroupV2Dir()
	}
}

func readHostMemSample() (s memSample) {
	readMemCounters(procVmstat, map[string]*memCounter{
		"pswpin":     &s.swapIn,
		"pswpout":    &s.swapOut,
		"pgmajfault": &s.majorFaults,
		"oom_kill":   &s.oomKills,
	})
	s.stallSome, s.stallFull = readMemPressure(procMemoryPressure)
	return s
}

// readCgroupMemSample reads the counters and slab memory [reclaimable,
// unreclaimable] of a cgroup v2 directory. cgroup v1 has no pressure or swap
// I/O, and its OOM count excludes child cgroups, so it isn't supported.
// Swap I/O also needs a recent kernel.
func readCgroupMemSample(dir string) (s memSample, slab *[2]uint64) {
	if dir == "" {
		return s, nil
	}
	var reclaimable, unreclaimable memCounter
	readMemCounters(filepath.Join(dir, "memory.stat"), map[string]*memCounter{
		"pswpin":             &s.swapIn,
		"pswpout":            &s.swapOut,
		"pgmajfault":         &s.majorFaults,
		"slab_reclaimable":   &reclaimable,
		"slab_unreclaimable": &unreclaimable,
	})
	readMemCounters(filepath.Join(dir, "memory.events"), map[string]*memCounter{
		"oom_kill": &s.oomKills,
	})
	s.stallSome, s.stallFull = readMemPressure(filepath.Join(dir, "memory.pressure"))
	if reclaimable.ok && unreclaimable.ok {
		slab = &[2]uint64{reclaimable.value, unreclaimable.value}
	}
	return s, slab
}

// readMemCounters fills the wanted counters from a file of "key value" lines.
// It stops once all are found. Counters that are missing keep ok=false.
func readMemCounters(path string, wanted map[string]*memCounter) {
	f, err := os.Open(path)
	if err != nil {
		return
	}
	defer f.Close()

	found := 0
	scanner := bufio.NewScanner(f)
	for found < len(wanted) && scanner.Scan() {
		key, value, _ := bytes.Cut(scanner.Bytes(), []byte{' '})
		counter, ok := wanted[string(key)]
		if !ok {
			continue
		}
		if v, err := strconv.ParseUint(string(value), 10, 64); err == nil {
			*counter = memCounter{value: v, ok: true}
			found++
		}
	}
}

// readMemPressure returns the cumulative stall times in microseconds from a
// PSI file. Both are missing if the kernel has PSI disabled.
func readMemPressure(path string) (some, full memCounter) {
	data, err := os.ReadFile(path)
	if err != nil {
		return some, full
	}
	for line := range strings.Lines(string(data)) {
		kind, _, _ := strings.Cut(line, " ")
		_, total, ok := strings.Cut(strings.TrimSpace(line), "total=")
		if !ok {
			continue
		}
		value, err := strconv.ParseUint(total, 10, 64)
		if err != nil {
			continue
		}
		switch kind {
		case "some":
			some = memCounter{value: value, ok: true}
		case "full":
			full = memCounter{value: value, ok: true}
		}
	}
	return some, full
}

// stallPercent converts a stall time to a percentage of the elapsed time.
func stallPercent(stallUs uint64, seconds float64) float64 {
	return utils.TwoDecimals(min(float64(stallUs)/(seconds*1e6)*100, 100))
}
