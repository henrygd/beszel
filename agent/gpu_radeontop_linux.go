//go:build linux

package agent

import (
	"bufio"
	"log/slog"
	"os/exec"
	"path/filepath"
	"strings"
	"sync"
	"time"
)

const (
	// radeontopStaleAfter is how old a radeontop sample may be before it is no longer reported.
	radeontopStaleAfter = 15 * time.Second
	// radeontopTicks is radeontop's register sampling rate per second. The default (120) costs
	// noticeable CPU on small APUs; 20 samples per second is plenty for a 1 second average.
	radeontopTicks = "20"
)

// radeontopUsage holds the most recent utilization sample produced by one radeontop process.
// It is safe for concurrent use by the reader goroutine and the poller.
type radeontopUsage struct {
	mu    sync.Mutex
	value float64
	at    time.Time
}

// set stores a new utilization sample.
//
// Inputs: v, utilization in percent (0-100).
// Outputs: none. Side effects: records the sample and the current time.
func (u *radeontopUsage) set(v float64) {
	u.mu.Lock()
	u.value, u.at = v, time.Now()
	u.mu.Unlock()
}

// get returns the latest utilization sample if it is still fresh.
//
// Inputs: none.
// Outputs: the utilization in percent and true, or 0 and false when no sample arrived
// within radeontopStaleAfter (radeontop not started yet, hung or exited).
func (u *radeontopUsage) get() (float64, bool) {
	u.mu.Lock()
	defer u.mu.Unlock()
	if u.at.IsZero() || time.Since(u.at) > radeontopStaleAfter {
		return 0, false
	}
	return u.value, true
}

// amdCardPciBus returns the PCI bus number of a DRM card in the hex form radeontop's -b flag expects.
//
// Inputs: cardPath, a sysfs DRM card directory such as /sys/class/drm/card0.
// Outputs: the bus (for example "04" for PCI address 0000:04:00.0) and true, or "" and false if
// the device symlink cannot be resolved or is not a PCI address.
func amdCardPciBus(cardPath string) (string, bool) {
	resolved, err := filepath.EvalSymlinks(filepath.Join(cardPath, "device"))
	if err != nil {
		return "", false
	}
	parts := strings.Split(filepath.Base(resolved), ":")
	if len(parts) != 3 || parts[1] == "" {
		return "", false
	}
	return parts[1], true
}

// runRadeontop runs one radeontop process for a PCI bus until it exits and records every utilization sample.
//
// Inputs: bus, the hex PCI bus number passed to -b; usage, where samples are stored.
// Outputs: the number of samples read and the error that ended the process (nil on a clean exit).
// Side effects: starts and waits for a child process; kills it if reading fails.
func runRadeontop(bus string, usage *radeontopUsage) (int, error) {
	cmd := exec.Command(radeontopCmd, "-d", "-", "-i", "1", "-t", radeontopTicks, "-b", bus)
	stdout, err := cmd.StdoutPipe()
	if err != nil {
		return 0, err
	}
	if err := cmd.Start(); err != nil {
		return 0, err
	}
	samples := 0
	scanner := bufio.NewScanner(stdout)
	for scanner.Scan() {
		if v, ok := parseRadeontopUsage(scanner.Text()); ok {
			usage.set(v)
			samples++
		}
	}
	if cmd.Process != nil {
		_ = cmd.Process.Kill()
	}
	return samples, cmd.Wait()
}

// keepRadeontopRunning restarts radeontop for one card whenever it exits, giving up after repeated failures
// that produced no samples.
//
// Inputs: bus, the hex PCI bus number; usage, where samples are stored.
// Outputs: none; returns only when it gives up. Side effects: logs warnings and sleeps between retries.
func keepRadeontopRunning(bus string, usage *radeontopUsage) {
	failures := 0
	for {
		samples, err := runRadeontop(bus, usage)
		if samples > 0 {
			failures = 0
		} else {
			failures++
		}
		if failures > maxFailureRetries {
			slog.Warn("Giving up on radeontop; AMD GPU usage will not be reported", "bus", bus, "err", err)
			return
		}
		if err != nil {
			slog.Warn("radeontop exited", "bus", bus, "err", err)
		}
		time.Sleep(retryWaitTime)
	}
}

// startRadeontopCollector starts AMD GPU collection that takes utilization from radeontop.
//
// Name, memory, temperature and power still come from amdgpu sysfs, because the sysfs
// gpu_busy_percent counter is unreliable on some APUs (for example Raven Ridge reports a
// constant 100) while radeontop reads the GRBM status through libdrm_amdgpu.
//
// Inputs: none (uses the AMD cards found under the DRM sysfs root).
// Outputs: true if at least one AMD card was found and polling started, false otherwise.
// Side effects: starts one radeontop process and goroutine per card, and one polling goroutine.
func (gm *GPUManager) startRadeontopCollector() bool {
	type card struct {
		path  string
		usage *radeontopUsage
	}
	cardPaths, err := filepath.Glob(filepath.Join(drmSysfsRoot, "card*"))
	if err != nil {
		return false
	}
	var cards []card
	for _, cardPath := range cardPaths {
		if strings.Contains(filepath.Base(cardPath), "-") || !isAmdGpu(cardPath) {
			continue
		}
		bus, ok := amdCardPciBus(cardPath)
		if !ok {
			slog.Warn("Cannot determine PCI bus for AMD GPU, skipping radeontop", "card", cardPath)
			continue
		}
		c := card{path: cardPath, usage: &radeontopUsage{}}
		go keepRadeontopRunning(bus, c.usage)
		cards = append(cards, c)
	}
	if len(cards) == 0 {
		return false
	}
	slog.Debug("Using radeontop for AMD GPU utilization", "cards", len(cards))
	go func() {
		for {
			hasData := false
			for _, c := range cards {
				if gm.updateAmdGpuDataWith(c.path, c.usage.get) {
					hasData = true
				}
			}
			if hasData {
				amdSysfsSleep(3000 * time.Millisecond)
			} else {
				amdSysfsSleep(retryWaitTime)
			}
		}
	}()
	return true
}
