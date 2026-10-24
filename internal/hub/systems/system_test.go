//go:build testing

package systems

import (
	"context"
	"net"
	"testing"
	"time"

	"github.com/henrygd/beszel/internal/common"
	"github.com/henrygd/beszel/internal/entities/container"
	"github.com/henrygd/beszel/internal/entities/system"
	"github.com/stretchr/testify/require"
	"golang.org/x/crypto/ssh"
)

func TestGetContainerCounts(t *testing.T) {
	tests := []struct {
		name     string
		stats    []*container.Stats
		expected []uint16
	}{
		{
			name:     "no containers",
			stats:    nil,
			expected: nil,
		},
		{
			name: "counts total and unhealthy containers",
			stats: []*container.Stats{
				{Health: container.DockerHealthHealthy},
				{Health: container.DockerHealthUnhealthy},
				{Health: container.DockerHealthNone},
				{Health: container.DockerHealthUnhealthy},
			},
			expected: []uint16{4, 2},
		},
		{
			name: "leaves stopped and paused containers out of the counts",
			stats: []*container.Stats{
				{Status: "Up 2 hours", Health: container.DockerHealthUnhealthy},
				{Status: "Up 3 days"},
				{Status: "Exited (0) 2 hours ago", Health: container.DockerHealthUnhealthy},
				{Status: "Up 2 days (Paused)"},
				{Status: "Created"},
			},
			expected: []uint16{2, 1},
		},
		{
			name: "counts crashed stopped containers as issues",
			stats: []*container.Stats{
				{Status: "Up 2 hours"},
				{Status: "Exited (1) 5 minutes ago"},
				{Status: "Exited (143) 5 minutes ago"},
				{Status: "Restarting (1) 5 seconds ago"},
			},
			expected: []uint16{1, 2},
		},
		{
			name:     "only cleanly stopped containers",
			stats:    []*container.Stats{{Status: "Exited (0) 5 minutes ago"}},
			expected: []uint16{0, 0},
		},
		{
			name:     "only crashed containers",
			stats:    []*container.Stats{{Status: "Exited (137) 5 minutes ago"}},
			expected: []uint16{0, 1},
		},
	}

	for _, tt := range tests {
		t.Run(tt.name, func(t *testing.T) {
			got := getContainerCounts(tt.stats)
			if len(got) != len(tt.expected) {
				t.Fatalf("expected %v, got %v", tt.expected, got)
			}
			for i := range got {
				if got[i] != tt.expected[i] {
					t.Fatalf("expected %v, got %v", tt.expected, got)
				}
			}
		})
	}
}

func TestIsStoppedContainer(t *testing.T) {
	tests := []struct {
		status  string
		stopped bool
	}{
		{"", false}, // older agents send running containers without a status
		{"Up 2 hours", false},
		{"Up Less than a second", false},
		{"Up 2 days (Paused)", true},
		{"Exited (0) 2 hours ago", true},
		{"Created", true},
		{"Restarting (1) 5 seconds ago", true},
		{"Dead", true},
	}
	for _, tt := range tests {
		t.Run(tt.status, func(t *testing.T) {
			require.Equal(t, tt.stopped, isStoppedContainer(&container.Stats{Status: tt.status}))
		})
	}
}

func TestIsCrashedContainer(t *testing.T) {
	tests := []struct {
		status  string
		crashed bool
	}{
		{"", false},
		{"Up 2 hours", false},
		{"Up 2 days (Paused)", false},
		{"Created", false},
		{"Exited (0) 2 hours ago", false},
		{"Exited (143) 2 hours ago", false}, // SIGTERM from docker stop
		{"Exited (137) 2 hours ago", true},  // SIGKILL, usually OOM
		{"Exited (1) 2 hours ago", true},
		{"Exited (255) Less than a second ago", true},
		{"Restarting (1) 5 seconds ago", true},
		{"Dead", true},
	}
	for _, tt := range tests {
		t.Run(tt.status, func(t *testing.T) {
			require.Equal(t, tt.crashed, isCrashedContainer(&container.Stats{Status: tt.status}))
		})
	}
}

func TestCombinedData_MigrateDeprecatedFields(t *testing.T) {
	t.Run("Migrate NetworkSent and NetworkRecv to Bandwidth", func(t *testing.T) {
		cd := &system.CombinedData{
			Stats: system.Stats{
				NetworkSent: 1.5, // 1.5 MB
				NetworkRecv: 2.5, // 2.5 MB
			},
		}
		migrateDeprecatedFields(cd, true)

		expectedSent := uint64(1.5 * 1024 * 1024)
		expectedRecv := uint64(2.5 * 1024 * 1024)

		if cd.Stats.Bandwidth[0] != expectedSent {
			t.Errorf("expected Bandwidth[0] %d, got %d", expectedSent, cd.Stats.Bandwidth[0])
		}
		if cd.Stats.Bandwidth[1] != expectedRecv {
			t.Errorf("expected Bandwidth[1] %d, got %d", expectedRecv, cd.Stats.Bandwidth[1])
		}
		if cd.Stats.NetworkSent != 0 || cd.Stats.NetworkRecv != 0 {
			t.Errorf("expected NetworkSent and NetworkRecv to be reset, got %f, %f", cd.Stats.NetworkSent, cd.Stats.NetworkRecv)
		}
	})

	t.Run("Migrate Info.Bandwidth to Info.BandwidthBytes", func(t *testing.T) {
		cd := &system.CombinedData{
			Info: system.Info{
				Bandwidth: 10.0, // 10 MB
			},
		}
		migrateDeprecatedFields(cd, true)

		expected := uint64(10 * 1024 * 1024)
		if cd.Info.BandwidthBytes != expected {
			t.Errorf("expected BandwidthBytes %d, got %d", expected, cd.Info.BandwidthBytes)
		}
		if cd.Info.Bandwidth != 0 {
			t.Errorf("expected Info.Bandwidth to be reset, got %f", cd.Info.Bandwidth)
		}
	})

	t.Run("Migrate DiskReadPs and DiskWritePs to DiskIO", func(t *testing.T) {
		cd := &system.CombinedData{
			Stats: system.Stats{
				DiskReadPs:  3.0, // 3 MB
				DiskWritePs: 4.0, // 4 MB
			},
		}
		migrateDeprecatedFields(cd, true)

		expectedRead := uint64(3 * 1024 * 1024)
		expectedWrite := uint64(4 * 1024 * 1024)

		if cd.Stats.DiskIO[0] != expectedRead {
			t.Errorf("expected DiskIO[0] %d, got %d", expectedRead, cd.Stats.DiskIO[0])
		}
		if cd.Stats.DiskIO[1] != expectedWrite {
			t.Errorf("expected DiskIO[1] %d, got %d", expectedWrite, cd.Stats.DiskIO[1])
		}
		if cd.Stats.DiskReadPs != 0 || cd.Stats.DiskWritePs != 0 {
			t.Errorf("expected DiskReadPs and DiskWritePs to be reset, got %f, %f", cd.Stats.DiskReadPs, cd.Stats.DiskWritePs)
		}
	})

	t.Run("Migrate ExtraFs DiskReadPs and DiskWritePs to DiskReadBytes and DiskWriteBytes", func(t *testing.T) {
		cd := &system.CombinedData{
			Stats: system.Stats{
				ExtraFs: map[string]*system.FsStats{
					"old": {DiskReadPs: 1.5, DiskWritePs: 2.5},
					"new": {DiskReadBytes: 100, DiskWriteBytes: 200},
					"nil": nil,
				},
			},
		}
		migrateDeprecatedFields(cd, true)

		old := cd.Stats.ExtraFs["old"]
		if old.DiskReadBytes != uint64(1.5*1024*1024) || old.DiskWriteBytes != uint64(2.5*1024*1024) {
			t.Errorf("expected migrated bytes, got %d, %d", old.DiskReadBytes, old.DiskWriteBytes)
		}
		if old.DiskReadPs != 0 || old.DiskWritePs != 0 {
			t.Errorf("expected DiskReadPs and DiskWritePs to be reset, got %f, %f", old.DiskReadPs, old.DiskWritePs)
		}
		if newFs := cd.Stats.ExtraFs["new"]; newFs.DiskReadBytes != 100 || newFs.DiskWriteBytes != 200 {
			t.Errorf("expected existing bytes to be kept, got %d, %d", newFs.DiskReadBytes, newFs.DiskWriteBytes)
		}
	})

	t.Run("Migrate memory GB fields to bytes", func(t *testing.T) {
		const gb = 1024 * 1024 * 1024
		cd := &system.CombinedData{
			Stats: system.Stats{Mem: 16, MemUsed: 4.5, MemBuffCache: 2, MemZfsArc: 1, Swap: 4, SwapUsed: 0.5},
		}
		migrateDeprecatedFields(cd, true)

		require.Equal(t, [4]uint64{16 * gb, 4.5 * gb, 2 * gb, 1 * gb}, cd.Stats.MemBytes)
		require.Equal(t, [2]uint64{4 * gb, 0.5 * gb}, cd.Stats.SwapBytes)
		// GB fields are kept for third-party integrations
		require.Equal(t, 16.0, cd.Stats.Mem)
		require.Equal(t, 4.5, cd.Stats.MemUsed)
		require.Equal(t, 0.5, cd.Stats.SwapUsed)
	})

	t.Run("Keep memory bytes and GB fields from newer agents", func(t *testing.T) {
		cd := &system.CombinedData{
			Stats: system.Stats{
				Mem: 0.06, MemUsed: 0.01, Swap: 0.03, SwapUsed: 0.01,
				MemBytes:  [4]uint64{64 << 20, 12 << 20, 3 << 20, 0},
				SwapBytes: [2]uint64{32 << 20, 1 << 20},
			},
		}
		migrateDeprecatedFields(cd, true)

		require.Equal(t, [4]uint64{64 << 20, 12 << 20, 3 << 20, 0}, cd.Stats.MemBytes)
		require.Equal(t, [2]uint64{32 << 20, 1 << 20}, cd.Stats.SwapBytes)
		require.Equal(t, 0.06, cd.Stats.Mem)
		require.Equal(t, 0.01, cd.Stats.MemUsed)
		require.Equal(t, 0.03, cd.Stats.Swap)
		require.Equal(t, 0.01, cd.Stats.SwapUsed)
	})

	t.Run("Migrate Info fields to Details struct", func(t *testing.T) {
		cd := &system.CombinedData{
			Stats: system.Stats{
				Mem: 16.0, // 16 GB
			},
			Info: system.Info{
				Hostname:      "test-host",
				KernelVersion: "6.8.0",
				Cores:         8,
				Threads:       16,
				CpuModel:      "Intel i7",
				Podman:        true,
				Os:            system.Linux,
			},
		}
		migrateDeprecatedFields(cd, true)

		if cd.Details == nil {
			t.Fatal("expected Details struct to be created")
		}
		if cd.Details.Hostname != "test-host" {
			t.Errorf("expected Hostname 'test-host', got '%s'", cd.Details.Hostname)
		}
		if cd.Details.Kernel != "6.8.0" {
			t.Errorf("expected Kernel '6.8.0', got '%s'", cd.Details.Kernel)
		}
		if cd.Details.Cores != 8 {
			t.Errorf("expected Cores 8, got %d", cd.Details.Cores)
		}
		if cd.Details.Threads != 16 {
			t.Errorf("expected Threads 16, got %d", cd.Details.Threads)
		}
		if cd.Details.CpuModel != "Intel i7" {
			t.Errorf("expected CpuModel 'Intel i7', got '%s'", cd.Details.CpuModel)
		}
		if cd.Details.Podman != true {
			t.Errorf("expected Podman true, got %v", cd.Details.Podman)
		}
		if cd.Details.Os != system.Linux {
			t.Errorf("expected Os Linux, got %d", cd.Details.Os)
		}
		expectedMem := uint64(16 * 1024 * 1024 * 1024)
		if cd.Details.MemoryTotal != expectedMem {
			t.Errorf("expected MemoryTotal %d, got %d", expectedMem, cd.Details.MemoryTotal)
		}

		if cd.Info.Hostname != "" || cd.Info.KernelVersion != "" || cd.Info.Cores != 0 || cd.Info.CpuModel != "" || cd.Info.Podman != false || cd.Info.Os != 0 {
			t.Errorf("expected Info fields to be reset, got %+v", cd.Info)
		}
	})

	t.Run("Do not migrate if Details already exists", func(t *testing.T) {
		cd := &system.CombinedData{
			Details: &system.Details{Hostname: "existing-host"},
			Info: system.Info{
				Hostname: "deprecated-host",
			},
		}
		migrateDeprecatedFields(cd, true)

		if cd.Details.Hostname != "existing-host" {
			t.Errorf("expected Hostname 'existing-host', got '%s'", cd.Details.Hostname)
		}
		if cd.Info.Hostname != "deprecated-host" {
			t.Errorf("expected Info.Hostname to remain 'deprecated-host', got '%s'", cd.Info.Hostname)
		}
	})

	t.Run("Do not create details if migrateDetails is false", func(t *testing.T) {
		cd := &system.CombinedData{
			Info: system.Info{
				Hostname: "deprecated-host",
			},
		}
		migrateDeprecatedFields(cd, false)

		if cd.Details != nil {
			t.Fatal("expected Details struct to not be created")
		}

		if cd.Info.Hostname != "" {
			t.Errorf("expected Info.Hostname to be reset, got '%s'", cd.Info.Hostname)
		}
	})
}

func TestSetDownAfterContextCancelled(t *testing.T) {
	ctx, cancel := context.WithCancel(context.Background())
	cancel()
	// manager is nil on purpose: setDown must bail out before touching the app
	sys := &System{Status: up, ctx: ctx}

	if err := sys.setDown(nil); err != context.Canceled {
		t.Fatalf("expected context.Canceled, got %v", err)
	}
	if sys.Status != up {
		t.Fatalf("status should be untouched, got %q", sys.Status)
	}
}

func TestSSHDisabledSkipsSSHFallback(t *testing.T) {
	t.Setenv("DISABLE_SSH", "true")
	// manager is nil on purpose: any SSH attempt would panic
	sys := &System{}

	var result string
	err := sys.request(context.Background(), common.GetContainerInfo, nil, &result)
	require.ErrorIs(t, err, errSSHDisabled)

	_, err = sys.fetchDataFromAgent(common.DataRequestOptions{})
	require.ErrorIs(t, err, errSSHDisabled)
}

func TestSSHFallbackDialsAgentUnlessDisabled(t *testing.T) {
	for _, tc := range []struct {
		name     string
		hubEnv   string
		wantDial bool
	}{
		{name: "enabled", wantDial: true},
		{name: "disabled on hub", hubEnv: "DISABLE_SSH"},
		{name: "disabled on hub with prefix", hubEnv: "BESZEL_HUB_DISABLE_SSH"},
	} {
		t.Run(tc.name, func(t *testing.T) {
			if tc.hubEnv != "" {
				t.Setenv(tc.hubEnv, "true")
			}
			listener, err := net.Listen("tcp", "127.0.0.1:0")
			require.NoError(t, err)
			defer listener.Close()
			accepted := make(chan struct{}, 1)
			go func() {
				if conn, err := listener.Accept(); err == nil {
					accepted <- struct{}{}
					conn.Close()
				}
			}()

			host, port, _ := net.SplitHostPort(listener.Addr().String())
			sm := &SystemManager{sshConfig: &ssh.ClientConfig{HostKeyCallback: ssh.InsecureIgnoreHostKey(), Timeout: time.Second}}
			sys := &System{Host: host, Port: port, Status: down, manager: sm, ctx: context.Background()}

			_, err = sys.fetchDataFromAgent(common.DataRequestOptions{})
			require.Error(t, err) // listener isn't a real agent
			if !tc.wantDial {
				require.ErrorIs(t, err, errSSHDisabled)
			}

			select {
			case <-accepted:
				require.True(t, tc.wantDial, "hub must not dial SSH when it is disabled")
			case <-time.After(200 * time.Millisecond):
				require.False(t, tc.wantDial, "hub must dial SSH when it is enabled")
			}
		})
	}
}

func TestCreateRecordsSavesCpuSockets(t *testing.T) {
	sys, app := newTestSystemWithHub(t)
	_, err := sys.createRecords(&system.CombinedData{Details: &system.Details{Hostname: "host", Sockets: 2}})
	require.NoError(t, err)
	record, err := app.FindRecordById("system_details", sys.Id)
	require.NoError(t, err)
	require.Equal(t, 2, record.GetInt("sockets"))
}

func TestMigrateDiskBytes(t *testing.T) {
	const gb = 1024 * 1024 * 1024
	data := &system.CombinedData{Stats: system.Stats{
		DiskTotal: 4.0 / 1024, DiskUsed: 1.0 / 1024,
		ExtraFs: map[string]*system.FsStats{
			"old": {DiskTotal: 2, DiskUsed: 0.5},
			"new": {DiskBytes: [2]uint64{2 << 20, 1 << 20}, DiskTotal: 99, DiskUsed: 99},
			"nil": nil,
		},
	}}
	migrateDeprecatedFields(data, true)
	require.Equal(t, [2]uint64{4 << 20, 1 << 20}, data.Stats.DiskBytes)
	require.Equal(t, [2]uint64{2 * gb, 0.5 * gb}, data.Stats.ExtraFs["old"].DiskBytes)
	require.Equal(t, [2]uint64{2 << 20, 1 << 20}, data.Stats.ExtraFs["new"].DiskBytes)
	require.Equal(t, 4.0/1024, data.Stats.DiskTotal)
	data.Stats.DiskBytes = [2]uint64{8 << 20, 3 << 20}
	migrateDeprecatedFields(data, true)
	require.Equal(t, [2]uint64{8 << 20, 3 << 20}, data.Stats.DiskBytes)
}
