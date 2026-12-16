package agent

import (
	"cmp"
	"os"
	"path/filepath"
	"runtime"
	"slices"
	"strings"
	"time"
)

const processCountsCacheDuration = 5 * time.Second

// maxProcessesForStateCounts bounds how many processes we'll scan for state counts.
// Getting a process's state means one read per PID, so above this limit we skip the
// scan entirely rather than pay that cost every cache interval.
const maxProcessesForStateCounts = 5000

// processCountsCache is shared across stats intervals and protected by Agent.Mutex.
// Cache failures too, so frequent live requests cannot repeatedly trigger a failed scan.
type processCountsCache struct {
	updated  time.Time
	counts   [6]uint32
	err      error
	disabled bool // set when counts wouldn't describe the monitored system
}

// processCountsSupported reports whether process counts describe the monitored system
// and are cheap to collect. Linux, macOS and FreeBSD qualify; gopsutil can't read process
// state on Windows. On Linux, PID 2 is kthreadd in the host PID namespace, and kernel threads are never
// visible from a container's own namespace. Counts are enabled on hosts and in containers
// sharing the host namespace (Docker `pid: host`, Kubernetes `hostPID`). They stay on in
// LXC system containers, where the agent reports the container itself as the system, and
// are disabled in other containers (Docker, Podman, Kubernetes pods), which only see
// their own processes.
func processCountsSupported() bool {
	switch runtime.GOOS {
	case "linux":
		return linuxHostPidNamespace(cmp.Or(os.Getenv("HOST_PROC"), "/proc")) ||
			lxcContainer("/run/systemd/container", "/proc/1/environ")
	case "darwin", "freebsd":
		return true
	default:
		return false
	}
}

// lxcContainer reports whether the agent runs in an LXC system container (Proxmox, LXD,
// Incus), using the same signals as systemd-detect-virt: the file systemd writes inside
// containers, falling back to the container variable LXC sets in init's environment.
func lxcContainer(systemdContainerPath, initEnvironPath string) bool {
	if b, err := os.ReadFile(systemdContainerPath); err == nil {
		return strings.HasPrefix(strings.TrimSpace(string(b)), "lxc")
	}
	b, err := os.ReadFile(initEnvironPath)
	return err == nil && slices.Contains(strings.Split(string(b), "\x00"), "container=lxc")
}

func linuxHostPidNamespace(procRoot string) bool {
	comm, err := os.ReadFile(filepath.Join(procRoot, "2", "comm"))
	return err == nil && strings.TrimSpace(string(comm)) == "kthreadd"
}

func (c *processCountsCache) get(now time.Time, collect func() ([6]uint32, error)) ([6]uint32, error) {
	if c.updated.IsZero() || now.Sub(c.updated) >= processCountsCacheDuration {
		c.counts, c.err = collect()
		c.updated = now
	}
	return c.counts, c.err
}
