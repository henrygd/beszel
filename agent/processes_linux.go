package agent

import (
	"bytes"
	"cmp"
	"fmt"
	"os"
	"slices"
)

// getProcessCounts returns process state counts as [running, sleeping, idle, stopped, zombie, blocked].
// It reads only /proc/<pid>/stat into a reused buffer instead of parsing the much larger
// /proc/<pid>/status for every process, which keeps the scan cheap on busy hosts.
func getProcessCounts() ([6]uint32, error) {
	var counts [6]uint32
	procRoot := cmp.Or(os.Getenv("HOST_PROC"), "/proc")
	dir, err := os.Open(procRoot)
	if err != nil {
		return counts, err
	}
	names, err := dir.Readdirnames(-1)
	dir.Close()
	if err != nil {
		return counts, err
	}
	pids := slices.DeleteFunc(names, func(name string) bool {
		return name == "" || name[0] < '0' || name[0] > '9'
	})
	if len(pids) > maxProcessesForStateCounts {
		return counts, fmt.Errorf("process count %d exceeds limit %d, skipping process state scan", len(pids), maxProcessesForStateCounts)
	}
	var buf [256]byte
	path := make([]byte, 0, len(procRoot)+16)
	for _, pid := range pids {
		path = append(path[:0], procRoot...)
		path = append(path, '/')
		path = append(path, pid...)
		path = append(path, "/stat"...)
		f, err := os.Open(string(path))
		if err != nil {
			continue // process exited since the directory listing
		}
		n, _ := f.Read(buf[:])
		f.Close()
		if i, ok := procStateIndex(buf[:n]); ok {
			counts[i]++
		}
	}
	return counts, nil
}

// procStateIndex maps the state field of a /proc/<pid>/stat line to its index in the
// counts array. The state follows the command name, which is wrapped in parentheses and
// may itself contain ") ", so it is found after the last ')'.
func procStateIndex(stat []byte) (int, bool) {
	end := bytes.LastIndexByte(stat, ')')
	if end < 0 || end+2 >= len(stat) {
		return 0, false
	}
	switch stat[end+2] {
	case 'R':
		return 0, true
	case 'S':
		return 1, true
	case 'I':
		return 2, true
	case 'T', 't': // stopped, or stopped by a debugger
		return 3, true
	case 'Z':
		return 4, true
	case 'D':
		return 5, true
	}
	return 0, false
}
