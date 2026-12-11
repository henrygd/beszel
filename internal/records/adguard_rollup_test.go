package records

import (
	"encoding/json"
	"testing"

	"github.com/henrygd/beszel/internal/entities/adguard"
	"github.com/stretchr/testify/assert"
	"github.com/stretchr/testify/require"
)

func TestSumAdguardStatsAcrossRollups(t *testing.T) {
	minute := func(q, bf uint64, off bool, ip, host string, ms float64) StatsRecord {
		sample := adguard.Sample{
			Queries: q, BlockedFiltering: bf, UpstreamMs: ms, UpstreamCount: 1,
			ProtectionEnabled: !off, Clients: []adguard.Client{{IP: ip, Hostname: host, Queries: q}},
		}
		if off {
			sample.OffMinutes = 1
		}
		body, err := json.Marshal(sample)
		require.NoError(t, err)
		return StatsRecord{Stats: body}
	}
	rolled := SumAdguardStats([]StatsRecord{
		minute(4, 1, true, "10.0.0.2", "a", 10),
		minute(6, 2, true, "10.0.0.2", "b", 20),
		minute(2, 0, false, "10.0.0.2", "", 30),
	})
	assert.Equal(t, uint64(12), rolled.Queries)
	assert.Equal(t, uint64(3), rolled.BlockedFiltering)
	assert.Equal(t, uint16(2), rolled.OffMinutes)
	assert.False(t, rolled.ProtectionEnabled)
	require.Len(t, rolled.Clients, 1)
	assert.Equal(t, "10.0.0.2", rolled.Clients[0].IP)
	assert.Equal(t, uint64(12), rolled.Clients[0].Queries)
	assert.Equal(t, "b", rolled.Clients[0].Hostname)
	avg, ok := adguard.UpstreamAverageMs(rolled.UpstreamMs, rolled.UpstreamCount)
	require.True(t, ok)
	assert.InDelta(t, 20, avg, 0.001)
}
