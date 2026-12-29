//go:build testing

package systems

import (
	"testing"

	"github.com/henrygd/beszel/internal/entities/system"
	"github.com/stretchr/testify/require"
)

func TestCreateRecordsSetsBandwidthSentRecv(t *testing.T) {
	tests := []struct {
		name      string
		bandwidth [2]uint64
	}{
		{"traffic", [2]uint64{1500, 64000}},
		// zero values must still be present so the UI keeps the split layout for idle systems
		{"idle", [2]uint64{0, 0}},
	}
	for _, tt := range tests {
		t.Run(tt.name, func(t *testing.T) {
			sys, app := newTestSystemWithHub(t)
			_, err := sys.createRecords(&system.CombinedData{
				Stats: system.Stats{Bandwidth: tt.bandwidth},
				// values from the agent are ignored in favor of Stats.Bandwidth
				Info: system.Info{BandwidthBytesSent: 1, BandwidthBytesRecv: 1},
			})
			require.NoError(t, err)

			record, err := app.FindRecordById("systems", sys.Id)
			require.NoError(t, err)
			var info map[string]any
			require.NoError(t, record.UnmarshalJSONField("info", &info))
			require.Contains(t, info, "bs")
			require.Contains(t, info, "br")
			require.EqualValues(t, tt.bandwidth[0], info["bs"])
			require.EqualValues(t, tt.bandwidth[1], info["br"])
		})
	}
}
