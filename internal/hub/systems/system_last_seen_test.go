//go:build testing

package systems

import (
	"testing"
	"time"

	"github.com/henrygd/beszel/internal/entities/system"
	"github.com/stretchr/testify/require"
)

func TestCreateRecordsSetsLastSeen(t *testing.T) {
	sys, app := newTestSystemWithHub(t)
	before := time.Now().Unix()
	// LastSeen is set by the hub, so a value from the agent must be overwritten
	_, err := sys.createRecords(&system.CombinedData{Info: system.Info{LastSeen: 1}})
	require.NoError(t, err)

	record, err := app.FindRecordById("systems", sys.Id)
	require.NoError(t, err)
	var info system.Info
	require.NoError(t, record.UnmarshalJSONField("info", &info))
	require.GreaterOrEqual(t, info.LastSeen, before)
	require.LessOrEqual(t, info.LastSeen, time.Now().Unix())
}
