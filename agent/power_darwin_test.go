//go:build darwin && testing

package agent

import (
	"strings"
	"sync"
	"testing"
	"time"

	"github.com/henrygd/beszel/internal/entities/system"
	"github.com/stretchr/testify/require"
)

var macmonBenchmarkLine = []byte(`{"dc_in_power":2.449468,"sys_power":2.214368,"all_power":0.12261,"chip_power":0.12261,"cpu_power":0.054275,"gpu_power":0.011977,"ane_power":0,"ram_power":0.056358,"gpu_usage":[461,0.021498],"temp":{"cpu_temp_avg":27.963501,"gpu_temp_avg":25.583015},"fans":[{"max_rpm":4900,"name":"fan0","rpm":1001}]}`)

func BenchmarkMacmonSample(b *testing.B) {
	gm := &GPUManager{GpuDataMap: make(map[string]*system.GPUData)}
	for b.Loop() {
		if !gm.parseMacmonLine(macmonBenchmarkLine) {
			b.Fatal("sample rejected")
		}
	}
}

func TestMacmonPowerFormats(t *testing.T) {
	for _, tc := range []struct {
		name, line string
		want       map[string]float64
	}{
		{
			"M4 fractional watts", string(macmonBenchmarkLine),
			map[string]float64{"dc_in": 2.449468, "system": 2.214368, "chip": 0.12261, "cpu": 0.054275, "gpu": 0.011977, "ane": 0, "dram": 0.056358},
		},
		{"macmon before 0.12", `{"all_power":0.123,"sys_power":0.84,"cpu_power":0.121,"gpu_power":0.002}`,
			map[string]float64{"cpu_gpu_ane": 0.123, "system": 0.84, "cpu": 0.121, "gpu": 0.002}},
		{"clamped system", `{"all_power":1,"chip_power":1,"sys_power":1,"dc_in_power":0}`,
			map[string]float64{"chip": 1, "dc_in": 0}},
		{"legacy system fallback", `{"all_power":0.42,"sys_power":0.42}`,
			map[string]float64{"cpu_gpu_ane": 0.42}},
		{"missing, null and zero", `{"dc_in_power":null,"sys_power":0,"cpu_power":0,"gpu_power":0,"ram_power":null}`,
			map[string]float64{"cpu": 0, "gpu": 0}},
		{"GPU metrics only", `{"gpu_usage":[100,0.25]}`, nil},
		{"no sources", `{"dc_in_power":null,"temp":{}}`, nil},
		{"negative is invalid", `{"cpu_power":-10}`, nil},
		{"malformed", `{"cpu_power":4`, nil},
		{"non-numeric", `{"cpu_power":"4"}`, nil},
	} {
		t.Run(tc.name, func(t *testing.T) {
			gm := &GPUManager{GpuDataMap: make(map[string]*system.GPUData)}
			valid := gm.parseMacmonLine([]byte(tc.line))
			require.Equal(t, tc.want != nil || tc.name == "GPU metrics only", valid)
			got := gm.macmonPowerStats(60000)
			if tc.want == nil {
				require.Nil(t, got)
			} else {
				require.InDeltaMapValues(t, tc.want, got, 1e-12)
			}
		})
	}
}

func TestMacmonPowerWindows(t *testing.T) {
	gm := &GPUManager{GpuDataMap: make(map[string]*system.GPUData)}
	start := time.Now()
	require.True(t, gm.parseMacmonSample([]byte(`{"cpu_power":5,"gpu_power":0.125}`), start.Add(macmonInterval)))
	require.True(t, gm.parseMacmonSample([]byte(`{"cpu_power":2.5,"ane_power":0}`), start.Add(2*macmonInterval)))
	require.False(t, gm.parseMacmonSample([]byte(`{"cpu_power":99`), start.Add(3*macmonInterval)))

	now := start.Add(2 * macmonInterval)
	history := gm.macmonPower
	require.InDeltaMapValues(t, map[string]float64{"cpu": 2.5, "ane": 0}, history.average(now, time.Second), 1e-12)
	require.InDeltaMapValues(t, map[string]float64{"cpu": 2.5, "ane": 0}, history.average(now.Add(2*time.Second), time.Second), 1e-12)
	require.InDeltaMapValues(t, map[string]float64{"cpu": 3.75, "gpu": 0.125, "ane": 0}, history.average(now, time.Minute), 1e-12)
	// Four seconds covers 1.5 s of the first sample and 2.5 s of the next.
	require.InDelta(t, 3.4375, history.average(now, 4*time.Second)["cpu"], 1e-12)
	require.Nil(t, history.average(now.Add(2*macmonInterval), time.Minute))
	require.False(t, gm.parseMacmonSample([]byte(`{"cpu_power":null}`), now.Add(macmonInterval)))
	require.Nil(t, history.average(now.Add(macmonInterval), time.Second))
}

func TestMacmonPowerHistoryWrap(t *testing.T) {
	gm := &GPUManager{GpuDataMap: make(map[string]*system.GPUData)}
	start := time.Now()
	gm.parseMacmonSample([]byte(`{"ram_power":0.5}`), start)
	for i := 1; i <= macmonPowerHistorySize; i++ {
		gm.parseMacmonSample([]byte(`{"cpu_power":0.1}`), start.Add(time.Duration(i)*macmonInterval))
	}
	now := start.Add(macmonPowerHistorySize * macmonInterval)
	require.InDeltaMapValues(t, map[string]float64{"cpu": 0.1}, gm.macmonPower.average(now, 65535*time.Millisecond), 1e-12)
}

func TestMacmonPowerStreamRestart(t *testing.T) {
	gm := &GPUManager{GpuDataMap: make(map[string]*system.GPUData)}
	require.True(t, gm.parseMacmonLine([]byte(`{"dc_in_power":2.4}`)))
	require.Contains(t, gm.macmonPowerStats(60000), "dc_in")

	require.ErrorIs(t, gm.readMacmonPipe(strings.NewReader("{invalid line}\n{}")), errNoValidData)
	require.Nil(t, gm.macmonPowerStats(60000))

	require.True(t, gm.parseMacmonLine([]byte(`{"cpu_power":0.75}`)))
	require.Equal(t, map[string]float64{"cpu": 0.75}, gm.macmonPowerStats(60000))
	require.NoError(t, gm.readMacmonPipe(strings.NewReader(`{"cpu_power":1}`)))
	require.Nil(t, gm.macmonPowerStats(60000))

	require.Error(t, gm.readMacmonPipe(strings.NewReader(strings.Repeat("x", 65537))))
	require.Nil(t, gm.macmonPowerStats(60000))
}

func TestMacmonPowerConcurrent(t *testing.T) {
	gm := &GPUManager{GpuDataMap: make(map[string]*system.GPUData)}
	require.True(t, gm.parseMacmonLine(macmonBenchmarkLine))
	var wg sync.WaitGroup
	wg.Go(func() {
		for range 200 {
			gm.parseMacmonLine(macmonBenchmarkLine)
		}
	})
	for _, window := range []uint16{1000, 60000} {
		wg.Go(func() {
			for range 200 {
				got := gm.macmonPowerStats(window)
				if got["cpu"] < 0.054274 || got["cpu"] > 0.054276 {
					t.Errorf("unexpected CPU power: %v", got)
				}
			}
		})
	}
	wg.Wait()
}
