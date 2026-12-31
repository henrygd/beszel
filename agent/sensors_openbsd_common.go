//go:build openbsd || testing

package agent

import (
	"context"
	"encoding/binary"
	"errors"
	"fmt"

	"github.com/shirou/gopsutil/v4/sensors"
	"golang.org/x/sys/unix"
)

// OpenBSD hw.sensors constants from <sys/sensors.h> and <sys/sysctl.h>.
const (
	openbsdHwSensors  = 11 // HW_SENSORS
	openbsdSensorTemp = 0  // SENSOR_TEMP

	openbsdSensorFInvalid = 0x0001 // SENSOR_FINVALID
	openbsdSensorFUnknown = 0x0002 // SENSOR_FUNKNOWN

	openbsdZeroCelsiusMicroKelvin = 273150000

	// struct sensordev { int num; char xname[16]; int maxnumt[SENSOR_MAX_TYPES]; int sensors_count; }
	openbsdSensorDevXnameOffset   = 4
	openbsdSensorDevXnameLen      = 16
	openbsdSensorDevMaxnumtOffset = 20 // maxnumt[SENSOR_TEMP]

	// struct sensor on all OpenBSD platforms built by Beszel (64-bit time_t and long):
	// char desc[32]; struct timeval tv (16); int64_t value; int type; int status; int numt; int flags.
	// Shorter buffers (e.g. 386) are skipped by the size check.
	openbsdSensorValueOffset = 48
	openbsdSensorFlagsOffset = 68
	openbsdSensorSize        = 72

	// upper bound for sensor device indices, guards against endless loops
	openbsdMaxSensorDevs = 1024
)

type openbsdSensorReader struct {
	// sensorDev returns struct sensordev for hw.sensors.<dev>
	sensorDev func(dev int) ([]byte, error)
	// sensor returns struct sensor for hw.sensors.<dev>.temp<index>
	sensor func(dev, index int) ([]byte, error)
}

// getOpenBSDSensorTemps walks hw.sensors like sysctl(8) and sensorsd(8):
// ENXIO marks a hole in the device list, ENOENT its end.
// Sensor keys follow sysctl naming, e.g. "cpu0.temp0", "acpitz0.temp0", "km0.temp0".
func getOpenBSDSensorTemps(ctx context.Context, r openbsdSensorReader) ([]sensors.TemperatureStat, error) {
	var temps []sensors.TemperatureStat
	for dev := range openbsdMaxSensorDevs {
		if err := ctx.Err(); err != nil {
			return temps, err
		}
		buf, err := r.sensorDev(dev)
		if err != nil {
			if errors.Is(err, unix.ENXIO) {
				continue
			}
			if errors.Is(err, unix.ENOENT) {
				break
			}
			return temps, err
		}
		if len(buf) < openbsdSensorDevMaxnumtOffset+4 {
			continue
		}
		xname := openbsdCString(buf[openbsdSensorDevXnameOffset : openbsdSensorDevXnameOffset+openbsdSensorDevXnameLen])
		numTemps := int(int32(binary.NativeEndian.Uint32(buf[openbsdSensorDevMaxnumtOffset:])))
		for i := range numTemps {
			sbuf, err := r.sensor(dev, i)
			if err != nil || len(sbuf) < openbsdSensorSize {
				continue
			}
			temp, ok := openbsdParseTempSensor(sbuf)
			if !ok {
				continue
			}
			temps = append(temps, sensors.TemperatureStat{
				SensorKey:   fmt.Sprintf("%s.temp%d", xname, i),
				Temperature: temp,
			})
		}
	}
	return temps, nil
}

// openbsdParseTempSensor converts a struct sensor of type SENSOR_TEMP (µK) to °C.
func openbsdParseTempSensor(buf []byte) (float64, bool) {
	flags := binary.NativeEndian.Uint32(buf[openbsdSensorFlagsOffset:])
	if flags&(openbsdSensorFInvalid|openbsdSensorFUnknown) != 0 {
		return 0, false
	}
	value := int64(binary.NativeEndian.Uint64(buf[openbsdSensorValueOffset:]))
	return float64(value-openbsdZeroCelsiusMicroKelvin) / 1e6, true
}

func openbsdCString(b []byte) string {
	for i, c := range b {
		if c == 0 {
			return string(b[:i])
		}
	}
	return string(b)
}
