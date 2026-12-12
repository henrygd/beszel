//go:build !darwin

package agent

import "github.com/shirou/gopsutil/v4/disk"

// diskutilPhysicalDisk is only implemented on darwin, where APFS volumes need
// mapping to their physical disk for I/O.
func diskutilPhysicalDisk(string) string { return "" }

// diskUsage returns gopsutil's disk usage unchanged. darwin adjusts APFS volumes.
func diskUsage(path string) (*disk.UsageStat, error) { return disk.Usage(path) }
