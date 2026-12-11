package common

import (
	"testing"

	"github.com/stretchr/testify/assert"
)

// TestActionNumbers pins every request number: they are the wire protocol,
// so reordering or inserting a constant must fail here.
func TestActionNumbers(t *testing.T) {
	cases := []struct {
		name   string
		action WebSocketAction
		want   int
	}{
		{"GetData", GetData, 0},
		{"CheckFingerprint", CheckFingerprint, 1},
		{"GetContainerLogs", GetContainerLogs, 2},
		{"GetContainerInfo", GetContainerInfo, 3},
		{"GetSmartData", GetSmartData, 4},
		{"GetSystemdInfo", GetSystemdInfo, 5},
		{"GetZfsData", GetZfsData, 6},
		{"SyncNetworkMonitors", SyncNetworkMonitors, 7},
		{"GetPackageUpdates", GetPackageUpdates, 8},
		{"GetSystemdLogs", GetSystemdLogs, 9},
		{"GetCapabilities", GetCapabilities, 100},
	}
	for _, c := range cases {
		assert.EqualValues(t, c.want, c.action, c.name)
	}
}
