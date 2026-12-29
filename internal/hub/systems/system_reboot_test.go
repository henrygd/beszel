//go:build testing

package systems

import (
	"testing"
	"time"

	"ganigeorgiev.com/pocketbase/pocketbase/core"
	"github.com/henrygd/beszel/internal/entities/system"
	"github.com/stretchr/testify/assert"
	"github.com/stretchr/testify/require"
)

// rebootCountHub counts reboot alerts.
type rebootCountHub struct {
	stubHub
	count *int
}

func (h rebootCountHub) HandleRebootAlert(*core.Record) error {
	*h.count++
	return nil
}

func TestCreateRecordsDetectsReboot(t *testing.T) {
	for _, tc := range []struct {
		name     string
		uptimes  []uint64
		lastSeen time.Duration // how long before the final update the system was last seen
		want     int
	}{
		{"first update", []uint64{30}, 0, 0},
		{"steady uptime", []uint64{1000, 1060}, time.Minute, 0},
		{"unchanged uptime", []uint64{1000, 1000}, time.Minute, 0},
		{"quick reboot", []uint64{1000, 30}, time.Minute, 1},
		{"alerts once per reboot", []uint64{1000, 30, 90}, time.Minute, 1},
		{"failed uptime read", []uint64{1000, 0}, time.Minute, 0},
		{"recovered uptime read", []uint64{1000, 0, 1120}, time.Minute, 0},
		{"long outage", []uint64{100000, 30}, 2 * time.Hour, 0},
	} {
		t.Run(tc.name, func(t *testing.T) {
			sys, app := newTestSystemWithHub(t)
			count := 0
			sys.manager.hub = rebootCountHub{stubHub{app}, &count}

			for i, uptime := range tc.uptimes {
				if i > 0 && i == len(tc.uptimes)-1 {
					record, err := app.FindRecordById("systems", sys.Id)
					require.NoError(t, err)
					var info system.Info
					require.NoError(t, record.UnmarshalJSONField("info", &info))
					info.LastSeen = time.Now().Add(-tc.lastSeen).Unix()
					record.Set("info", info)
					require.NoError(t, app.SaveNoValidate(record))
				}
				_, err := sys.createRecords(&system.CombinedData{Info: system.Info{Uptime: uptime}})
				require.NoError(t, err)
			}
			assert.Equal(t, tc.want, count)
		})
	}
}
