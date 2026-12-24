//go:build testing

package agent

import (
	"context"
	"encoding/binary"
	"errors"
	"testing"

	"github.com/stretchr/testify/assert"
	"github.com/stretchr/testify/require"
	"golang.org/x/sys/unix"
)

type fakeOpenBSDSensor struct {
	celsius float64
	flags   uint32
}

type fakeOpenBSDDev struct {
	xname string
	err   error
	temps []fakeOpenBSDSensor
}

func openbsdSensorDevBytes(xname string, numTemps int) []byte {
	buf := make([]byte, 4+16+4*23+4)
	copy(buf[openbsdSensorDevXnameOffset:openbsdSensorDevXnameOffset+openbsdSensorDevXnameLen], xname)
	binary.NativeEndian.PutUint32(buf[openbsdSensorDevMaxnumtOffset:], uint32(numTemps))
	return buf
}

func openbsdSensorBytes(s fakeOpenBSDSensor) []byte {
	buf := make([]byte, openbsdSensorSize)
	microKelvin := int64(s.celsius*1e6) + openbsdZeroCelsiusMicroKelvin
	binary.NativeEndian.PutUint64(buf[openbsdSensorValueOffset:], uint64(microKelvin))
	binary.NativeEndian.PutUint32(buf[openbsdSensorFlagsOffset:], s.flags)
	return buf
}

func fakeOpenBSDReader(devs []fakeOpenBSDDev) openbsdSensorReader {
	return openbsdSensorReader{
		sensorDev: func(dev int) ([]byte, error) {
			if dev >= len(devs) {
				return nil, unix.ENOENT
			}
			if devs[dev].err != nil {
				return nil, devs[dev].err
			}
			return openbsdSensorDevBytes(devs[dev].xname, len(devs[dev].temps)), nil
		},
		sensor: func(dev, index int) ([]byte, error) {
			return openbsdSensorBytes(devs[dev].temps[index]), nil
		},
	}
}

func TestGetOpenBSDSensorTemps(t *testing.T) {
	devs := []fakeOpenBSDDev{
		{xname: "cpu0", temps: []fakeOpenBSDSensor{{celsius: 45.5}}},
		{err: unix.ENXIO}, // detached device leaves a hole
		{xname: "acpitz0", temps: []fakeOpenBSDSensor{{celsius: 27.8}}},
		{xname: "nvme0", temps: []fakeOpenBSDSensor{
			{celsius: 38},
			{celsius: 99, flags: openbsdSensorFInvalid},
			{celsius: 51.25},
		}},
		{xname: "aibs0"}, // no temperature sensors
		{xname: "it0", temps: []fakeOpenBSDSensor{{celsius: 12, flags: openbsdSensorFUnknown}}},
	}

	temps, err := getOpenBSDSensorTemps(context.Background(), fakeOpenBSDReader(devs))

	require.NoError(t, err)
	require.Len(t, temps, 4)
	expected := []struct {
		key  string
		temp float64
	}{
		{"cpu0.temp0", 45.5},
		{"acpitz0.temp0", 27.8},
		{"nvme0.temp0", 38},
		{"nvme0.temp2", 51.25},
	}
	for i, e := range expected {
		assert.Equal(t, e.key, temps[i].SensorKey)
		assert.InDelta(t, e.temp, temps[i].Temperature, 0.001)
	}
}

func TestGetOpenBSDSensorTempsShortSensorBuffer(t *testing.T) {
	reader := openbsdSensorReader{
		sensorDev: func(dev int) ([]byte, error) {
			if dev > 0 {
				return nil, unix.ENOENT
			}
			return openbsdSensorDevBytes("cpu0", 1), nil
		},
		sensor: func(dev, index int) ([]byte, error) {
			return openbsdSensorBytes(fakeOpenBSDSensor{celsius: 40})[:68], nil // 386 struct size
		},
	}
	temps, err := getOpenBSDSensorTemps(context.Background(), reader)
	require.NoError(t, err)
	assert.Empty(t, temps)
}

func TestGetOpenBSDSensorTempsNoSensors(t *testing.T) {
	temps, err := getOpenBSDSensorTemps(context.Background(), fakeOpenBSDReader(nil))
	require.NoError(t, err)
	assert.Empty(t, temps)
}

func TestGetOpenBSDSensorTempsUnexpectedError(t *testing.T) {
	devs := []fakeOpenBSDDev{
		{xname: "cpu0", temps: []fakeOpenBSDSensor{{celsius: 40}}},
		{err: unix.EPERM},
	}
	temps, err := getOpenBSDSensorTemps(context.Background(), fakeOpenBSDReader(devs))
	assert.ErrorIs(t, err, unix.EPERM)
	require.Len(t, temps, 1)
}

func TestGetOpenBSDSensorTempsSensorReadError(t *testing.T) {
	reader := openbsdSensorReader{
		sensorDev: func(dev int) ([]byte, error) {
			if dev > 0 {
				return nil, unix.ENOENT
			}
			return openbsdSensorDevBytes("km0", 2), nil
		},
		sensor: func(dev, index int) ([]byte, error) {
			if index == 0 {
				return nil, errors.New("gone")
			}
			return openbsdSensorBytes(fakeOpenBSDSensor{celsius: 60}), nil
		},
	}
	temps, err := getOpenBSDSensorTemps(context.Background(), reader)
	require.NoError(t, err)
	require.Len(t, temps, 1)
	assert.Equal(t, "km0.temp1", temps[0].SensorKey)
}

func TestGetOpenBSDSensorTempsContextCancelled(t *testing.T) {
	ctx, cancel := context.WithCancel(context.Background())
	cancel()
	temps, err := getOpenBSDSensorTemps(ctx, fakeOpenBSDReader([]fakeOpenBSDDev{{xname: "cpu0"}}))
	assert.Empty(t, temps)
	assert.ErrorIs(t, err, context.Canceled)
}

func TestOpenBSDCString(t *testing.T) {
	assert.Equal(t, "acpitz0", openbsdCString([]byte("acpitz0\x00\x00garbage")))
	assert.Equal(t, "abcd", openbsdCString([]byte("abcd")))
}
