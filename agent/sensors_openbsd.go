//go:build openbsd

package agent

import (
	"context"
	_ "unsafe" // for go:linkname

	"github.com/shirou/gopsutil/v4/sensors"
	"golang.org/x/sys/unix"
)

// unixSysctl is the MIB-based sysctl wrapper of x/sys/unix, which calls libc's
// sysctl(3). x/sys only exports name-based lookups, and its name table lacks
// hw.sensors, so the numeric MIB has to be passed directly.
//
//go:linkname unixSysctl golang.org/x/sys/unix.sysctl
func unixSysctl(mib []int32, old *byte, oldlen *uintptr, new *byte, newlen uintptr) error

func openbsdSysctlRaw(mib ...int32) ([]byte, error) {
	var n uintptr
	if err := unixSysctl(mib, nil, &n, nil, 0); err != nil {
		return nil, err
	}
	if n == 0 {
		return nil, nil
	}
	buf := make([]byte, n)
	if err := unixSysctl(mib, &buf[0], &n, nil, 0); err != nil {
		return nil, err
	}
	return buf[:n], nil
}

var getSensorTemps = func(ctx context.Context) ([]sensors.TemperatureStat, error) {
	return getOpenBSDSensorTemps(ctx, openbsdSensorReader{
		sensorDev: func(dev int) ([]byte, error) {
			return openbsdSysctlRaw(unix.CTL_HW, openbsdHwSensors, int32(dev))
		},
		sensor: func(dev, index int) ([]byte, error) {
			return openbsdSysctlRaw(unix.CTL_HW, openbsdHwSensors, int32(dev), openbsdSensorTemp, int32(index))
		},
	})
}
