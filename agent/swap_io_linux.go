//go:build linux

package agent

import (
	"bufio"
	"bytes"
	"math"
	"os"
	"path/filepath"
	"strconv"
	"time"

	"github.com/henrygd/beszel/internal/entities/system"
)

// procVmstat is a variable so tests can point it at a fixture.
var procVmstat = "/proc/vmstat"

// swapCounter is a cumulative kernel counter. ok is false if the kernel doesn't expose it.
type swapCounter struct {
	value uint64
	ok    bool
}

// delta returns the increase since prev, or 0 if the counter went backwards.
// It returns false if either reading is missing.
func (c swapCounter) delta(prev swapCounter) (uint64, bool) {
	if !c.ok || !prev.ok {
		return 0, false
	}
	return saturatingSub(c.value, prev.value), true
}

// swapSample is one read of the cumulative swap counters.
type swapSample struct {
	swapIn, swapOut swapCounter // pages
	at              time.Time
}

// swapTracker derives swap I/O rates from cumulative kernel counters.
type swapTracker struct {
	prev      map[uint16]swapSample // last sample per cache interval
	resolved  bool                  // whether scoped and cgroupDir are set
	scoped    bool                  // read the container's cgroup instead of the host's counters
	cgroupDir string                // empty if scoped but not in the cgroup v2 hierarchy
}

// update sets stats.SwapIO if the kernel reports swap I/O. Otherwise it stays
// nil, so the hub can tell it apart from zero.
func (m *swapTracker) update(cacheTimeMs uint16, forceUseCgroup bool, stats *system.Stats) {
	if !m.resolved {
		m.resolve(forceUseCgroup)
	}

	path := procVmstat
	if m.scoped {
		// cgroup v1 has no swap I/O counters, so it isn't supported
		if m.cgroupDir == "" {
			return
		}
		path = filepath.Join(m.cgroupDir, "memory.stat")
	}
	cur := readSwapSample(path)
	cur.at = time.Now()

	prev, ok := m.prev[cacheTimeMs]
	if m.prev == nil {
		m.prev = make(map[uint16]swapSample)
	}
	m.prev[cacheTimeMs] = cur

	elapsed := cur.at.Sub(prev.at)
	if !ok || elapsed <= 0 {
		return
	}
	cur.setStats(prev, elapsed.Seconds(), stats)
}

// setStats stores the swap I/O rates since prev in stats.
func (s swapSample) setStats(prev swapSample, seconds float64, stats *system.Stats) {
	swapIn, okIn := s.swapIn.delta(prev.swapIn)
	swapOut, okOut := s.swapOut.delta(prev.swapOut)
	if !okIn || !okOut {
		return
	}
	bytesPerPage := float64(os.Getpagesize())
	stats.SwapIO = &[2]uint64{
		uint64(math.Round(float64(swapIn) * bytesPerPage / seconds)),
		uint64(math.Round(float64(swapOut) * bytesPerPage / seconds)),
	}
}

// resolve picks the source of the counters. /proc/vmstat is host-wide even
// inside a container, so use the cgroup in the same cases as the CPU metrics.
// The root cgroup covers the whole host, so the host's counters are used there.
func (m *swapTracker) resolve(forceUseCgroup bool) {
	m.resolved = true
	m.scoped = useCgroup(forceUseCgroup) && !inRootCgroupV2()
	if m.scoped {
		m.cgroupDir, _ = cgroupV2Dir()
	}
}

// readSwapSample reads pswpin and pswpout from /proc/vmstat or a cgroup v2
// memory.stat, which use the same "key value" format. cgroups only have them
// on recent kernels. It stops once both are found.
func readSwapSample(path string) (s swapSample) {
	f, err := os.Open(path)
	if err != nil {
		return s
	}
	defer f.Close()

	scanner := bufio.NewScanner(f)
	for !(s.swapIn.ok && s.swapOut.ok) && scanner.Scan() {
		key, value, _ := bytes.Cut(scanner.Bytes(), []byte{' '})
		var counter *swapCounter
		switch string(key) {
		case "pswpin":
			counter = &s.swapIn
		case "pswpout":
			counter = &s.swapOut
		default:
			continue
		}
		if v, err := strconv.ParseUint(string(value), 10, 64); err == nil {
			*counter = swapCounter{value: v, ok: true}
		}
	}
	return s
}
