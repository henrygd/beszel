package common

import (
	"testing"

	"github.com/fxamacker/cbor/v2"
	"github.com/stretchr/testify/assert"
	"github.com/stretchr/testify/require"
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
		{"GetCronJobs", GetCronJobs, 101},
		{"GetTimers", GetTimers, 102},
	}
	for _, c := range cases {
		assert.EqualValues(t, c.want, c.action, c.name)
	}
}

// TestCronAnswerKeys pins the integer keys of the cron answer.
func TestCronAnswerKeys(t *testing.T) {
	answer := CronAnswer{
		Entries: []CronEntry{{Source: "/etc/crontab", User: "root", Schedule: "@daily",
			Command: "run-parts /etc/cron.daily", Line: 3, Disabled: true, Env: false}},
		Unreadable: []string{"/etc/cron.d/locked"},
		Truncated:  true,
	}
	data, err := cbor.Marshal(answer)
	require.NoError(t, err)
	var raw map[int]any
	require.NoError(t, cbor.Unmarshal(data, &raw))
	assert.Equal(t, true, raw[2])
	assert.Equal(t, []any{"/etc/cron.d/locked"}, raw[1])
	entries := raw[0].([]any)
	require.Len(t, entries, 1)
	entry := map[int]any{}
	for k, v := range entries[0].(map[any]any) {
		entry[int(k.(uint64))] = v
	}
	assert.Equal(t, map[int]any{0: "/etc/crontab", 1: "root", 2: "@daily",
		3: "run-parts /etc/cron.daily", 4: uint64(3), 5: true, 6: false}, entry)
}

// TestTimersAnswerKeys pins the integer keys of the timers answer.
func TestTimersAnswerKeys(t *testing.T) {
	answer := TimersAnswer{
		Timers: []Timer{{Name: "backup.timer", Activates: "backup.service", Next: 1700000060000,
			Last: 1700000000000, Result: "success", State: "active", Description: "Nightly backup"}},
		Truncated: true,
	}
	data, err := cbor.Marshal(answer)
	require.NoError(t, err)
	var raw map[int]any
	require.NoError(t, cbor.Unmarshal(data, &raw))
	assert.Len(t, raw, 2)
	assert.Equal(t, true, raw[1])
	timers := raw[0].([]any)
	require.Len(t, timers, 1)
	timer := map[int]any{}
	for k, v := range timers[0].(map[any]any) {
		timer[int(k.(uint64))] = v
	}
	assert.Equal(t, map[int]any{0: "backup.timer", 1: "backup.service", 2: uint64(1700000060000),
		3: uint64(1700000000000), 4: "success", 5: "active", 6: "Nightly backup"}, timer)
}
