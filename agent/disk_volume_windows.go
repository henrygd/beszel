package agent

import (
	"iter"
	"path/filepath"
	"strings"
	"unsafe"

	"github.com/shirou/gopsutil/v4/disk"
	"golang.org/x/sys/windows"
)

var resolveFolderVolume = windowsFolderVolume
var readFolderVolumeCounters = windowsFolderVolumeCounters

// windowsFolderVolume resolves an NTFS folder mount point to the volume device
// that Windows accepts for disk I/O queries.
func windowsFolderVolume(mountpoint string) (string, bool) {
	mountpoint = filepath.Clean(mountpoint)
	if _, ok := windowsVolumeName(filepath.VolumeName(mountpoint)); !ok || !filepath.IsAbs(mountpoint) {
		return "", false
	}
	if _, driveRoot := windowsVolumeName(mountpoint); driveRoot {
		return "", false
	}

	path, err := windows.UTF16PtrFromString(mountpoint + `\`)
	if err != nil {
		return "", false
	}
	var volume [50]uint16
	if err := windows.GetVolumeNameForVolumeMountPoint(path, &volume[0], uint32(len(volume))); err != nil {
		return "", false
	}
	// CreateFile opens the volume itself only when the trailing separator is omitted.
	return strings.TrimSuffix(windows.UTF16ToString(volume[:]), `\`), true
}

func addFolderVolumeDiskIO(counters map[string]disk.IOCountersStat, devices iter.Seq[string]) {
	for device := range devices {
		if !strings.HasPrefix(device, `\\?\Volume{`) {
			continue
		}
		if _, exists := counters[device]; exists {
			continue
		}
		if count, err := readFolderVolumeCounters(device); err == nil {
			counters[device] = count
		}
	}
}

// diskPerformance matches DISK_PERFORMANCE from winioctl.h.
type diskPerformance struct {
	bytesRead, bytesWritten int64
	readTime, writeTime     int64
	idleTime                int64
	readCount, writeCount   uint32
	queueDepth, splitCount  uint32
	queryTime               int64
	storageDeviceNumber     uint32
	storageManagerName      [8]uint16
	_                       uint32
}

func windowsFolderVolumeCounters(device string) (disk.IOCountersStat, error) {
	path, err := windows.UTF16PtrFromString(device)
	if err != nil {
		return disk.IOCountersStat{}, err
	}
	handle, err := windows.CreateFile(path, 0, windows.FILE_SHARE_READ|windows.FILE_SHARE_WRITE, nil, windows.OPEN_EXISTING, 0, 0)
	if err != nil {
		return disk.IOCountersStat{}, err
	}
	defer windows.CloseHandle(handle)

	const ioctlDiskPerformance = 0x70020
	var perf diskPerformance
	var returned uint32
	err = windows.DeviceIoControl(handle, ioctlDiskPerformance, nil, 0, (*byte)(unsafe.Pointer(&perf)), uint32(unsafe.Sizeof(perf)), &returned, nil)
	if err != nil {
		return disk.IOCountersStat{}, err
	}

	const ticksPerMillisecond = 10_000
	return disk.IOCountersStat{
		Name:       device,
		ReadBytes:  uint64(perf.bytesRead),
		WriteBytes: uint64(perf.bytesWritten),
		ReadCount:  uint64(perf.readCount),
		WriteCount: uint64(perf.writeCount),
		ReadTime:   uint64(perf.readTime / ticksPerMillisecond),
		WriteTime:  uint64(perf.writeTime / ticksPerMillisecond),
	}, nil
}
