//go:build testing

package systems

import (
	"testing"

	"github.com/henrygd/beszel/internal/entities/system"
	"github.com/stretchr/testify/require"
)

func TestCreateRecordsSetsSwapPct(t *testing.T) {
	const gb = 1024 * 1024 * 1024
	tests := []struct {
		name string
		swap [2]uint64
		want any // nil when the key must be missing
	}{
		{"in use", [2]uint64{8 * gb, 2 * gb}, 25.0},
		{"unused", [2]uint64{8 * gb, 0}, 0.0},
		// no swap configured leaves the dashboard cell empty instead of 0%
		{"no swap", [2]uint64{}, nil},
	}
	for _, tt := range tests {
		t.Run(tt.name, func(t *testing.T) {
			sys, app := newTestSystemWithHub(t)
			_, err := sys.createRecords(&system.CombinedData{
				Stats: system.Stats{SwapBytes: tt.swap},
				// a value from the agent is ignored in favor of the computed one
				Info: system.Info{SwapPct: new(99.0)},
			})
			require.NoError(t, err)

			record, err := app.FindRecordById("systems", sys.Id)
			require.NoError(t, err)
			var info map[string]any
			require.NoError(t, record.UnmarshalJSONField("info", &info))
			if tt.want == nil {
				require.NotContains(t, info, "sp")
			} else {
				require.Equal(t, tt.want, info["sp"])
			}
		})
	}
}
