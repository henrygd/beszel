//go:build testing

package systems_test

import (
	"encoding/json"
	"testing"

	"github.com/henrygd/beszel/internal/entities/adguard"
	"github.com/henrygd/beszel/internal/entities/system"
	"github.com/henrygd/beszel/internal/tests"
	"github.com/stretchr/testify/assert"
	"github.com/stretchr/testify/require"
)

func TestCreateRecordsAdguardDedupesSameSample(t *testing.T) {
	hub, user := tests.GetHubWithUser(t)
	defer hub.Cleanup()
	records, err := tests.CreateSystems(hub, 1, user.Id, "up")
	require.NoError(t, err)
	sys, err := hub.GetSystemManager().GetSystem(records[0].Id)
	require.NoError(t, err)

	sample := &adguard.Sample{
		ID: "same", Queries: 4, BlockedFiltering: 1, ProtectionEnabled: false, OffMinutes: 1,
		Clients: []adguard.Client{{IP: "10.0.0.2", Hostname: "dns", Queries: 4}},
	}
	data := roundTrip(t, &system.CombinedData{Info: system.Info{AdguardConfigured: true}, Adguard: sample})
	_, err = sys.CreateRecords(data)
	require.NoError(t, err)
	_, err = sys.CreateRecords(data)
	require.NoError(t, err)

	var rows []struct {
		Stats string `db:"stats"`
	}
	require.NoError(t, hub.DB().NewQuery("SELECT stats FROM adguard_stats WHERE system = {:system}").Bind(map[string]any{"system": records[0].Id}).All(&rows))
	require.Len(t, rows, 1)
	var got adguard.Sample
	require.NoError(t, json.Unmarshal([]byte(rows[0].Stats), &got))
	assert.Equal(t, uint64(4), got.Queries)
	assert.False(t, got.ProtectionEnabled)
	assert.Equal(t, "10.0.0.2", got.Clients[0].IP)
}
