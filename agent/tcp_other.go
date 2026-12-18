//go:build !linux

package agent

// getTcpConnections returns zeros where the kernel's TCP summary counters
// aren't available, so no TCP connection stats are sent.
func getTcpConnections() [3]uint32 {
	return [3]uint32{}
}
