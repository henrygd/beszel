//go:build !linux

package agent

// startRadeontopCollector reports that the radeontop collector does not exist on this platform.
//
// Inputs: none.
// Outputs: always false, so the collector is never started.
func (gm *GPUManager) startRadeontopCollector() bool {
	return false
}
