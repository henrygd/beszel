//go:build darwin

package agent

import "time"

const (
	macmonInterval = macmonIntervalMs * time.Millisecond
	// Cover the longest polling interval representable by CacheTimeMs, plus
	// the sample overlapping its start.
	macmonPowerHistorySize = (1<<16-1)/macmonIntervalMs + 2
)

var macmonPowerSources = [...]string{"dc_in", "system", "chip", "cpu_gpu_ane", "cpu", "gpu", "ane", "dram"}

type macmonPowerSample struct {
	at          time.Time
	watts       [len(macmonPowerSources)]float64
	hasReadings bool
}

func (s macmonSample) powerReadings(at time.Time) macmonPowerSample {
	chip, legacyTotal := s.ChipPower, s.AllPower
	if chip >= 0 {
		// In the chip_power schema, all_power is a deprecated alias.
		legacyTotal = -1
	}
	systemPower := s.SystemPower
	// macmon uses zero for unavailable system power and may clamp its
	// estimate to the chip total. In either case there's no distinct reading.
	if systemPower <= max(0, chip, legacyTotal) {
		systemPower = -1
	}
	sample := macmonPowerSample{
		at:    at,
		watts: [len(macmonPowerSources)]float64{s.DCInPower, systemPower, chip, legacyTotal, s.CPUPower, s.GPUPower, s.ANEPower, s.RAMPower},
	}
	for _, watts := range sample.watts {
		if watts >= 0 {
			sample.hasReadings = true
			break
		}
	}
	return sample
}

// macmonPowerHistory is guarded by GPUManager's mutex. A fixed-size history
// gives live and long-interval requests independent views of the same stream.
type macmonPowerHistory struct {
	samples [macmonPowerHistorySize]macmonPowerSample
	next    int
}

func (h *macmonPowerHistory) add(sample macmonPowerSample) {
	h.samples[h.next] = sample
	h.next = (h.next + 1) % len(h.samples)
}

func (gm *GPUManager) macmonPowerStats(cacheTimeMs uint16) map[string]float64 {
	gm.Lock()
	defer gm.Unlock()
	if gm.macmonPower == nil {
		return nil
	}
	return gm.macmonPower.average(time.Now(), time.Duration(cacheTimeMs)*time.Millisecond)
}

func (h *macmonPowerHistory) average(now time.Time, window time.Duration) map[string]float64 {
	n := len(h.samples)
	latest := h.samples[(h.next+n-1)%n]
	if latest.at.IsZero() || now.Sub(latest.at) >= 2*macmonInterval {
		return nil
	}

	cutoff := now.Add(-window)
	if !latest.at.After(cutoff) {
		// Live requests can arrive more often than macmon emits samples.
		// In between updates, use the latest fresh sample.
		cutoff = latest.at.Add(-time.Nanosecond)
	}
	var energy, seconds [len(macmonPowerSources)]float64
	for offset := 1; offset <= n; offset++ {
		sample := h.samples[(h.next+n-offset)%n]
		if !sample.at.After(cutoff) {
			break
		}
		covered := min(sample.at.Sub(cutoff), macmonInterval).Seconds()
		for i, watts := range sample.watts {
			if watts >= 0 {
				energy[i] += watts * covered
				seconds[i] += covered
			}
		}
	}

	var averages map[string]float64
	for i, source := range macmonPowerSources {
		if seconds[i] > 0 {
			if averages == nil {
				averages = make(map[string]float64, len(macmonPowerSources))
			}
			averages[source] = energy[i] / seconds[i]
		}
	}
	return averages
}
