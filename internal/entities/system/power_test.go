package system

import (
	"encoding/json"
	"testing"

	"github.com/fxamacker/cbor/v2"
	"github.com/stretchr/testify/require"
)

func TestSystemPowerTransport(t *testing.T) {
	type legacyStats struct {
		Cpu float64 `cbor:"0,keyasint"`
	}
	stats := Stats{Cpu: 12.5, Power: map[string]float64{"dc_in": 2.449468, "gpu": 0.011977, "ane": 0}}
	data, err := cbor.Marshal(stats)
	require.NoError(t, err)
	var keys map[int]cbor.RawMessage
	require.NoError(t, cbor.Unmarshal(data, &keys))
	require.Contains(t, keys, 47)
	var decoded Stats
	require.NoError(t, cbor.Unmarshal(data, &decoded))
	require.Equal(t, stats.Power, decoded.Power)
	var legacy legacyStats
	require.NoError(t, cbor.Unmarshal(data, &legacy))
	require.Equal(t, stats.Cpu, legacy.Cpu)

	data, err = cbor.Marshal(legacy)
	require.NoError(t, err)
	var fromOldAgent Stats
	require.NoError(t, cbor.Unmarshal(data, &fromOldAgent))
	require.Nil(t, fromOldAgent.Power)
	data, err = cbor.Marshal(fromOldAgent)
	require.NoError(t, err)
	keys = nil
	require.NoError(t, cbor.Unmarshal(data, &keys))
	require.NotContains(t, keys, 47)

	jsonData, err := json.Marshal(stats)
	require.NoError(t, err)
	require.JSONEq(t, `{"dc_in":2.449468,"gpu":0.011977,"ane":0}`, powerJSON(t, jsonData))
	jsonData, err = json.Marshal(fromOldAgent)
	require.NoError(t, err)
	require.Empty(t, powerJSON(t, jsonData))
}

func powerJSON(t *testing.T, data []byte) string {
	t.Helper()
	var payload map[string]json.RawMessage
	require.NoError(t, json.Unmarshal(data, &payload))
	return string(payload["pw"])
}
