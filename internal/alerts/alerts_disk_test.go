//go:build testing

package alerts_test

import (
	"encoding/json"
	"testing"
	"testing/synctest"
	"time"

	"github.com/henrygd/beszel/internal/entities/system"
	beszelTests "github.com/henrygd/beszel/internal/tests"

	"ganigeorgiev.com/pocketbase/dbx"
	"ganigeorgiev.com/pocketbase/pocketbase/tools/types"
	"github.com/stretchr/testify/assert"
	"github.com/stretchr/testify/require"
)

// TestDiskAlertExtraFsMultiMinute tests that multi-minute disk alerts correctly use
// historical per-minute values for extra (non-root) filesystems, not the current live snapshot.
func TestDiskAlertExtraFsMultiMinute(t *testing.T) {
	t.Run("legacy GB", func(t *testing.T) { testDiskAlertExtraFsMultiMinute(t, false) })
	t.Run("small byte capacity", func(t *testing.T) { testDiskAlertExtraFsMultiMinute(t, true) })
}

func testDiskAlertExtraFsMultiMinute(t *testing.T, bytes bool) {
	hub, user := beszelTests.GetHubWithUser(t)
	defer hub.Cleanup()

	systems, err := beszelTests.CreateSystems(hub, 1, user.Id, "paused")
	require.NoError(t, err)
	systemRecord := systems[0]

	// Disk alert: threshold 80%, min=2 (requires historical averaging)
	diskAlert, err := beszelTests.CreateRecord(hub, "alerts", map[string]any{
		"name":   "Disk",
		"system": systemRecord.Id,
		"user":   user.Id,
		"value":  80, // threshold: 80%
		"min":    2,  // 2 minutes - requires historical averaging
	})
	require.NoError(t, err)
	assert.False(t, diskAlert.GetBool("triggered"), "Alert should not be triggered initially")

	am := hub.GetAlertManager()
	now := time.Now().UTC()

	extraFsHigh := map[string]*system.FsStats{
		"/mnt/data": {DiskTotal: 1000, DiskUsed: 920}, // 92% - above threshold
	}

	if bytes {
		extraFsHigh["/mnt/data"] = &system.FsStats{DiskBytes: [2]uint64{1000000, 920000}}
	}

	// Insert 4 historical records spread over 3 minutes (same pattern as battery tests).
	// The oldest record must predate (now - 2min) so the alert time window is valid.
	recordTimes := []time.Duration{
		-180 * time.Second, // 3 min ago - anchors oldest record before alert.time
		-90 * time.Second,
		-60 * time.Second,
		-30 * time.Second,
	}

	for _, offset := range recordTimes {
		stats := system.Stats{
			DiskPct: 30, // root disk at 30% - below threshold
			ExtraFs: extraFsHigh,
		}
		statsJSON, _ := json.Marshal(stats)

		recordTime := now.Add(offset)
		record, err := beszelTests.CreateRecord(hub, "system_stats", map[string]any{
			"system": systemRecord.Id,
			"type":   "1m",
			"stats":  string(statsJSON),
		})
		require.NoError(t, err)
		record.SetRaw("created", recordTime.Format(types.DefaultDateLayout))
		err = hub.SaveNoValidate(record)
		require.NoError(t, err)
	}

	// Production live snapshots have already passed through Hub migration.
	// Keep historical records above in their original format to test old data.
	liveExtraFs := func(input map[string]*system.FsStats) map[string]*system.FsStats {
		output := make(map[string]*system.FsStats, len(input))
		for name, fs := range input {
			output[name] = &system.FsStats{DiskBytes: system.DiskCapacityBytes(fs.DiskBytes, fs.DiskTotal, fs.DiskUsed)}
		}
		return output
	}

	combinedDataHigh := &system.CombinedData{
		Stats: system.Stats{
			DiskPct: 30,
			ExtraFs: liveExtraFs(extraFsHigh),
		},
		Info: system.Info{
			DiskPct: 30,
		},
	}

	systemRecord.Set("updated", now)

	synctest.Test(t, func(t *testing.T) {
		require.NoError(t, am.HandleSystemAlerts(systemRecord, combinedDataHigh))
	})

	diskAlert, err = hub.FindFirstRecordByFilter("alerts", "id={:id}", dbx.Params{"id": diskAlert.Id})
	require.NoError(t, err)
	assert.True(t, diskAlert.GetBool("triggered"),
		"Alert SHOULD be triggered when extra disk average (92%%) exceeds threshold (80%%)")

	// --- Resolution: extra disk drops to 50%, alert should resolve ---

	extraFsLow := map[string]*system.FsStats{
		"/mnt/data": {DiskTotal: 1000, DiskUsed: 500}, // 50% - below threshold
	}

	if bytes {
		extraFsLow["/mnt/data"] = &system.FsStats{DiskBytes: [2]uint64{1000000, 500000}}
	}

	newNow := now.Add(2 * time.Minute)
	recordTimesLow := []time.Duration{
		-180 * time.Second,
		-90 * time.Second,
		-60 * time.Second,
		-30 * time.Second,
	}

	for _, offset := range recordTimesLow {
		stats := system.Stats{
			DiskPct: 30,
			ExtraFs: extraFsLow,
		}
		statsJSON, _ := json.Marshal(stats)

		recordTime := newNow.Add(offset)
		record, err := beszelTests.CreateRecord(hub, "system_stats", map[string]any{
			"system": systemRecord.Id,
			"type":   "1m",
			"stats":  string(statsJSON),
		})
		require.NoError(t, err)
		record.SetRaw("created", recordTime.Format(types.DefaultDateLayout))
		err = hub.SaveNoValidate(record)
		require.NoError(t, err)
	}

	combinedDataLow := &system.CombinedData{
		Stats: system.Stats{
			DiskPct: 30,
			ExtraFs: liveExtraFs(extraFsLow),
		},
		Info: system.Info{
			DiskPct: 30,
		},
	}

	systemRecord.Set("updated", newNow)

	synctest.Test(t, func(t *testing.T) {
		require.NoError(t, am.HandleSystemAlerts(systemRecord, combinedDataLow))
	})

	diskAlert, err = hub.FindFirstRecordByFilter("alerts", "id={:id}", dbx.Params{"id": diskAlert.Id})
	require.NoError(t, err)
	assert.False(t, diskAlert.GetBool("triggered"),
		"Alert should be resolved when extra disk average (50%%) drops below threshold (80%%)")
}
