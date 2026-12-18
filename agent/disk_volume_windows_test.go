//go:build testing

package agent

import (
	"errors"
	"slices"
	"testing"

	"github.com/henrygd/beszel/internal/entities/system"
	"github.com/shirou/gopsutil/v4/disk"
	"github.com/stretchr/testify/require"
)

func TestWindowsFolderMountDiskIO(t *testing.T) {
	const mountpoint = `C:\Drives\Archive`
	const volume = `\\?\Volume{0ec5cb61-222e-4e86-a87d-8980b46e11d0}`
	originalResolver := resolveFolderVolume
	originalRead := readFolderVolumeCounters
	t.Cleanup(func() {
		resolveFolderVolume = originalResolver
		readFolderVolumeCounters = originalRead
	})
	resolveFolderVolume = func(name string) (string, bool) {
		if name == mountpoint {
			return volume, true
		}
		return "", false
	}

	initial := disk.IOCountersStat{Name: volume, ReadBytes: 1024, WriteBytes: 2048}
	sample := initial
	readFolderVolumeCounters = func(device string) (disk.IOCountersStat, error) {
		require.Equal(t, volume, device)
		return sample, nil
	}

	a := &Agent{fsStats: make(map[string]*system.FsStats)}
	discovery := diskDiscovery{
		agent: a,
		ctx:   fsRegistrationContext{isWindows: true},
		usageFn: func(path string) (*disk.UsageStat, error) {
			require.Equal(t, mountpoint, path)
			return &disk.UsageStat{}, nil
		},
	}
	discovery.addConfiguredExtraFsEntry(mountpoint, "Archive disk")
	require.Contains(t, a.fsStats, volume)
	require.Equal(t, mountpoint, a.fsStats[volume].Mountpoint)
	require.Equal(t, "Archive disk", a.fsStats[volume].Name)

	discovery.addFsStat("D:", `D:\`, false, "")
	drive := disk.IOCountersStat{Name: "D:", ReadBytes: 32, WriteBytes: 64}
	a.initializeDiskIoStats(map[string]disk.IOCountersStat{"D:": drive})
	require.ElementsMatch(t, []string{volume, "D:"}, a.fsNames)
	require.Equal(t, initial.ReadBytes, a.fsStats[volume].TotalRead)
	require.Equal(t, initial.WriteBytes, a.fsStats[volume].TotalWrite)
	require.Equal(t, drive.ReadBytes, a.fsStats["D:"].TotalRead)

	sample.ReadBytes += 4096
	sample.WriteBytes += 8192
	periodic := map[string]disk.IOCountersStat{"D:": drive}
	addFolderVolumeDiskIO(periodic, slices.Values(a.fsNames))
	require.Equal(t, sample, periodic[volume])
	require.Equal(t, drive, periodic["D:"])

	readFolderVolumeCounters = func(string) (disk.IOCountersStat, error) {
		return disk.IOCountersStat{}, errors.New("volume unavailable")
	}
	periodic = map[string]disk.IOCountersStat{"D:": drive}
	addFolderVolumeDiskIO(periodic, slices.Values(a.fsNames))
	require.NotContains(t, periodic, volume)
	require.Equal(t, drive, periodic["D:"])
}
