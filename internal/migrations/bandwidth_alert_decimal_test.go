//go:build testing

package migrations_test

import (
	"strings"
	"testing"

	"ganigeorgiev.com/pocketbase/pocketbase/core"
	beszelTests "github.com/henrygd/beszel/internal/tests"
	"github.com/stretchr/testify/require"
)

func TestBandwidthAlertDecimalMigration(t *testing.T) {
	hub, user := beszelTests.GetHubWithUser(t)
	defer hub.Cleanup()

	var migration *core.Migration
	for _, item := range core.AppMigrations.Items() {
		if strings.HasSuffix(item.File, "_bandwidth_alert_decimal.go") {
			migration = item
		}
	}
	require.NotNil(t, migration)

	tests := []struct {
		name            string
		alert           string
		value, up, down float64
	}{
		{"2 GB/s", "Bandwidth", 2048, 2000, 2048},
		{"0.3 GB/s", "Bandwidth", 307.2, 300, 307.2},
		{"5 GB/s", "Bandwidth", 5120, 5000, 5120},
		{"0.1 GB/s stays in MB/s on the way down", "Bandwidth", 102.4, 100, 100},
		{"MB/s", "Bandwidth", 100, 100, 100},
		{"fractional MB/s", "Bandwidth", 50.5, 50.5, 50.5},
		{"other alert", "Memory", 51.2, 51.2, 51.2},
		{"other alert on the GB/s grid", "Temperature", 102.4, 102.4, 102.4},
	}
	systems, err := beszelTests.CreateSystems(hub, len(tests), user.Id, "paused")
	require.NoError(t, err)
	ids := make([]string, len(tests))
	for i, tt := range tests {
		record, err := beszelTests.CreateRecord(hub, "alerts", map[string]any{
			"name": tt.alert, "system": systems[i].Id, "user": user.Id, "value": tt.value, "min": 10,
		})
		require.NoError(t, err)
		ids[i] = record.Id
	}
	check := func(want func(i int) float64) {
		t.Helper()
		for i, tt := range tests {
			record, err := hub.FindRecordById("alerts", ids[i])
			require.NoError(t, err)
			require.InDelta(t, want(i), record.GetFloat("value"), 1e-6, tt.name)
		}
	}

	require.NoError(t, migration.Up(hub))
	check(func(i int) float64 { return tests[i].up })
	require.NoError(t, migration.Down(hub))
	check(func(i int) float64 { return tests[i].down })
}
