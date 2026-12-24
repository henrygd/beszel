//go:build !windows

package agent

import (
	"iter"

	"github.com/shirou/gopsutil/v4/disk"
)

func resolveFolderVolume(string) (string, bool) { return "", false }

func addFolderVolumeDiskIO(map[string]disk.IOCountersStat, iter.Seq[string]) {}
