package agent

import (
	"bytes"
	"context"
	"fmt"
	"os/exec"
	"time"
)

const psTimeout = 5 * time.Second

// getProcessCounts returns process state counts as [running, sleeping, idle, stopped, zombie, blocked].
// macOS only reports real run states through ps, which works them out from each process's
// threads; the state in sysctl kern.proc.all is "running" for every live process. One ps
// call for all processes replaces gopsutil's ps call per process.
func getProcessCounts() ([6]uint32, error) {
	ctx, cancel := context.WithTimeout(context.Background(), psTimeout)
	defer cancel()
	out, err := exec.CommandContext(ctx, "/bin/ps", "-axo", "state=").Output()
	if err != nil {
		return [6]uint32{}, err
	}
	counts, total := parsePsStates(out)
	if total > maxProcessesForStateCounts {
		return [6]uint32{}, fmt.Errorf("process count %d exceeds limit %d, skipping process state scan", total, maxProcessesForStateCounts)
	}
	return counts, nil
}

// parsePsStates tallies the first letter of each line of `ps -o state=` output and
// returns the counts and the number of processes listed. On macOS, I means sleeping for
// more than about 20 seconds rather than an idle kernel thread, so it counts as sleeping.
func parsePsStates(out []byte) (counts [6]uint32, total int) {
	for len(out) > 0 {
		var line []byte
		line, out, _ = bytes.Cut(out, []byte{'\n'})
		line = bytes.TrimSpace(line)
		if len(line) == 0 {
			continue
		}
		total++
		switch line[0] {
		case 'R':
			counts[0]++
		case 'S', 'I':
			counts[1]++
		case 'T':
			counts[3]++
		case 'Z':
			counts[4]++
		case 'U': // uninterruptible wait
			counts[5]++
		}
	}
	return counts, total
}
