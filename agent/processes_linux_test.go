//go:build linux

package agent

import (
	"fmt"
	"os"
	"path/filepath"
	"testing"

	"github.com/stretchr/testify/require"
)

func processFixture(t testing.TB, n int) {
	t.Helper()
	root := t.TempDir()
	t.Setenv("HOST_PROC", root)
	// Include an unreadable process: it does not contribute to a tracked state.
	states := []string{"R", "S", "I", "T", "Z", "D", ""}
	// A name containing ") Z (" checks the state is read after the last ')'.
	names := []string{"fixture", "a) Z (b"}
	for i := range n {
		dir := filepath.Join(root, fmt.Sprint(i+1))
		require.NoError(t, os.Mkdir(dir, 0755))
		state := states[i%len(states)]
		if state != "" {
			stat := fmt.Sprintf("%d (%s) %s 1 1 1 0 -1 4194560 0 0 0 0 0 0 0 0 20 0 1 0 2 0\n", i+1, names[i%len(names)], state)
			require.NoError(t, os.WriteFile(filepath.Join(dir, "stat"), []byte(stat), 0644))
		}
	}
	// Non-PID entries in /proc are ignored.
	require.NoError(t, os.Mkdir(filepath.Join(root, "self"), 0755))
	require.NoError(t, os.WriteFile(filepath.Join(root, "stat"), []byte("cpu 1 2 3\n"), 0644))
}

func TestProcStateIndex(t *testing.T) {
	tests := []struct {
		stat  string
		index int
		ok    bool
	}{
		{"1 (systemd) S 0 1", 1, true},
		{"2 (kthreadd) S 0 0", 1, true},
		{"3 (worker) R 2 0", 0, true},
		{"4 (kworker/0:0H) I 2 0", 2, true},
		{"5 (stopped) T 1 5", 3, true},
		{"6 (traced) t 1 6", 3, true},
		{"7 (defunct) Z 1 7", 4, true},
		{"8 (io) D 1 8", 5, true},
		{"9 (a) Z (b) R 1 9", 0, true},
		{"10 (dead) X 1 10", 0, false},
		{"11 (truncated)", 0, false},
		{"", 0, false},
	}
	for _, tt := range tests {
		index, ok := procStateIndex([]byte(tt.stat))
		require.Equal(t, tt.ok, ok, tt.stat)
		if tt.ok {
			require.Equal(t, tt.index, index, tt.stat)
		}
	}
}

func TestLinuxHostPidNamespace(t *testing.T) {
	tests := []struct {
		name string
		comm string // empty: no PID 2
		want bool
	}{
		{"host namespace", "kthreadd\n", true},
		{"container namespace without PID 2", "", false},
		{"container namespace with another PID 2", "sh\n", false},
	}
	for _, tt := range tests {
		t.Run(tt.name, func(t *testing.T) {
			root := t.TempDir()
			if tt.comm != "" {
				require.NoError(t, os.Mkdir(filepath.Join(root, "2"), 0755))
				require.NoError(t, os.WriteFile(filepath.Join(root, "2", "comm"), []byte(tt.comm), 0644))
			}
			require.Equal(t, tt.want, linuxHostPidNamespace(root))
		})
	}
}

func TestProcessCountsSupportedUsesHostProc(t *testing.T) {
	root := t.TempDir()
	require.NoError(t, os.Mkdir(filepath.Join(root, "2"), 0755))
	require.NoError(t, os.WriteFile(filepath.Join(root, "2", "comm"), []byte("kthreadd\n"), 0644))
	t.Setenv("HOST_PROC", root)
	require.True(t, processCountsSupported())
}

func TestLxcContainer(t *testing.T) {
	tests := []struct {
		name             string
		systemdContainer string // empty: file absent
		initEnviron      string // empty: file absent
		want             bool
	}{
		{"systemd reports lxc", "lxc\n", "", true},
		{"systemd reports lxc-libvirt", "lxc-libvirt\n", "", true},
		{"systemd reports docker", "docker\n", "container=lxc\x00", false},
		{"init environ has container=lxc", "", "PATH=/bin\x00container=lxc\x00", true},
		{"init environ has other container", "", "container=podman\x00", false},
		{"no signals", "", "", false},
	}
	for _, tt := range tests {
		t.Run(tt.name, func(t *testing.T) {
			dir := t.TempDir()
			containerPath := filepath.Join(dir, "container")
			environPath := filepath.Join(dir, "environ")
			if tt.systemdContainer != "" {
				require.NoError(t, os.WriteFile(containerPath, []byte(tt.systemdContainer), 0644))
			}
			if tt.initEnviron != "" {
				require.NoError(t, os.WriteFile(environPath, []byte(tt.initEnviron), 0644))
			}
			require.Equal(t, tt.want, lxcContainer(containerPath, environPath))
		})
	}
}

func TestGetProcessCounts(t *testing.T) {
	processFixture(t, 7)
	counts, err := getProcessCounts()
	require.NoError(t, err)
	require.Equal(t, [6]uint32{1, 1, 1, 1, 1, 1}, counts)
}

func TestGetProcessCountsEnumerationFailure(t *testing.T) {
	t.Setenv("HOST_PROC", filepath.Join(t.TempDir(), "missing"))
	_, err := getProcessCounts()
	require.Error(t, err)
}

func TestGetProcessCountsOverLimit(t *testing.T) {
	processFixture(t, maxProcessesForStateCounts+1)
	counts, err := getProcessCounts()
	require.Error(t, err)
	require.Equal(t, [6]uint32{}, counts)
}

func TestGetProcessCountsAtLimit(t *testing.T) {
	processFixture(t, maxProcessesForStateCounts)
	counts, err := getProcessCounts()
	require.NoError(t, err)
	require.NotEqual(t, [6]uint32{}, counts)
}

// Synthetic proc trees measure scan scaling; real-host cost is measured separately.
func BenchmarkProcessCountsScaling(b *testing.B) {
	for _, n := range []int{100, 1000, 2000} {
		b.Run(fmt.Sprint(n), func(b *testing.B) {
			processFixture(b, n)
			b.ReportAllocs()
			b.ResetTimer()
			for b.Loop() {
				if _, err := getProcessCounts(); err != nil {
					b.Fatal(err)
				}
			}
		})
	}
}
