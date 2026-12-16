//go:build !linux && !darwin

package agent

import (
	"fmt"

	"github.com/shirou/gopsutil/v4/process"
)

// getProcessCounts returns process state counts as [running, sleeping, idle, stopped, zombie, blocked].
// processCountsSupported limits this to FreeBSD, where gopsutil reads each process's
// state with a single sysctl.
func getProcessCounts() ([6]uint32, error) {
	var counts [6]uint32
	pids, err := process.Pids()
	if err != nil {
		return counts, err
	}
	if len(pids) > maxProcessesForStateCounts {
		return counts, fmt.Errorf("process count %d exceeds limit %d, skipping process state scan", len(pids), maxProcessesForStateCounts)
	}
	// Construct by PID to avoid NewProcess reading creation times we never use.
	for _, pid := range pids {
		p := process.Process{Pid: pid}
		statuses, err := p.Status()
		if err != nil || len(statuses) == 0 {
			continue
		}
		switch statuses[0] {
		case process.Running:
			counts[0]++
		case process.Sleep:
			counts[1]++
		case process.Idle:
			counts[2]++
		case process.Stop:
			counts[3]++
		case process.Zombie:
			counts[4]++
		case process.Blocked:
			counts[5]++
		}
	}
	return counts, nil
}
