//go:build !darwin

package agent

type macmonPowerHistory struct{}

func (gm *GPUManager) macmonPowerStats(uint16) map[string]float64 { return nil }

// startPowermetricsCollector is a no-op on non-darwin platforms; the real implementation is in gpu_darwin.go.
func (gm *GPUManager) startPowermetricsCollector() {}

// startMacmonCollector is a no-op on non-darwin platforms; the real implementation is in gpu_darwin.go.
func (gm *GPUManager) startMacmonCollector() {}
