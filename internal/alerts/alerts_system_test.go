//go:build testing

package alerts_test

import (
	"sync"
	"testing"
	"testing/synctest"
	"time"

	"ganigeorgiev.com/pocketbase/dbx"
	"ganigeorgiev.com/pocketbase/pocketbase/core"
	"github.com/henrygd/beszel/internal/alerts"
	"github.com/henrygd/beszel/internal/entities/system"
	beszelTests "github.com/henrygd/beszel/internal/tests"
	"github.com/stretchr/testify/assert"
	"github.com/stretchr/testify/require"
)

type systemAlertValueSetter[T any] func(info *system.Info, stats *system.Stats, value T)

type systemAlertTestFixture struct {
	hub     *beszelTests.TestHub
	alertID string
	system  *core.Record
	submit  func(*system.CombinedData) error
}

func createCombinedData[T any](value T, setValue systemAlertValueSetter[T]) *system.CombinedData {
	var data system.CombinedData
	setValue(&data.Info, &data.Stats, value)
	return &data
}

func newSystemAlertTestFixture(t *testing.T, alertName string, min int, threshold float64) *systemAlertTestFixture {
	t.Helper()

	hub, user := beszelTests.GetHubWithUser(t)

	systems, err := beszelTests.CreateSystems(hub, 1, user.Id, "up")
	require.NoError(t, err)
	systemRecord := systems[0]

	sysManagerSystem, err := hub.GetSystemManager().GetSystemFromStore(systemRecord.Id)
	require.NoError(t, err)
	require.NotNil(t, sysManagerSystem)
	sysManagerSystem.StopUpdater()

	userSettings, err := hub.FindFirstRecordByFilter("user_settings", "user={:user}", map[string]any{"user": user.Id})
	require.NoError(t, err)
	userSettings.Set("settings", `{"emails":["test@example.com"],"webhooks":[]}`)
	require.NoError(t, hub.Save(userSettings))

	alertRecord, err := beszelTests.CreateRecord(hub, "alerts", map[string]any{
		"name":   alertName,
		"system": systemRecord.Id,
		"user":   user.Id,
		"min":    min,
		"value":  threshold,
	})
	require.NoError(t, err)

	assert.False(t, alertRecord.GetBool("triggered"), "Alert should not be triggered initially")

	alertsCache := hub.GetAlertManager().GetSystemAlertsCache()
	cachedAlerts := alertsCache.GetAlertsExcludingNames(systemRecord.Id, "Status")
	assert.Len(t, cachedAlerts, 1, "Alert should be in cache")

	return &systemAlertTestFixture{
		hub:     hub,
		alertID: alertRecord.Id,
		system:  systemRecord,
		submit: func(data *system.CombinedData) error {
			_, err := sysManagerSystem.CreateRecords(data)
			return err
		},
	}
}

func (fixture *systemAlertTestFixture) cleanup() {
	fixture.hub.Cleanup()
}

func submitValue[T any](fixture *systemAlertTestFixture, t *testing.T, value T, setValue systemAlertValueSetter[T]) {
	t.Helper()
	require.NoError(t, fixture.submit(createCombinedData(value, setValue)))
}

func (fixture *systemAlertTestFixture) assertTriggered(t *testing.T, triggered bool, message string) {
	t.Helper()

	alertRecord, err := fixture.hub.FindRecordById("alerts", fixture.alertID)
	require.NoError(t, err)
	assert.Equal(t, triggered, alertRecord.GetBool("triggered"), message)
}

func waitForSystemAlert(d time.Duration) {
	time.Sleep(d)
	synctest.Wait()
}

func testOneMinuteSystemAlert[T any](t *testing.T, alertName string, threshold float64, setValue systemAlertValueSetter[T], triggerValue, resolveValue T) {
	t.Helper()
	fixture := newSystemAlertTestFixture(t, alertName, 1, threshold)
	defer fixture.cleanup()

	synctest.Test(t, func(t *testing.T) {
		submitValue(fixture, t, triggerValue, setValue)
		waitForSystemAlert(time.Second)

		fixture.assertTriggered(t, true, "Alert should be triggered")
		assert.Equal(t, 1, fixture.hub.TestMailer.TotalSend(), "An email should have been sent")

		submitValue(fixture, t, resolveValue, setValue)
		waitForSystemAlert(time.Second)

		fixture.assertTriggered(t, false, "Alert should be untriggered")
		assert.Equal(t, 2, fixture.hub.TestMailer.TotalSend(), "A second email should have been sent for untriggering the alert")

		waitForSystemAlert(time.Minute)
	})
}

func testMultiMinuteSystemAlert[T any](t *testing.T, alertName string, threshold float64, min int, setValue systemAlertValueSetter[T], baselineValue, triggerValue, resolveValue T) {
	t.Helper()
	fixture := newSystemAlertTestFixture(t, alertName, min, threshold)
	defer fixture.cleanup()

	synctest.Test(t, func(t *testing.T) {
		submitValue(fixture, t, baselineValue, setValue)
		waitForSystemAlert(time.Minute + time.Second)
		fixture.assertTriggered(t, false, "Alert should not be triggered yet")

		submitValue(fixture, t, triggerValue, setValue)
		waitForSystemAlert(time.Minute)
		fixture.assertTriggered(t, false, "Alert should not be triggered until the history window is full")

		submitValue(fixture, t, triggerValue, setValue)
		waitForSystemAlert(time.Second)
		fixture.assertTriggered(t, true, "Alert should be triggered")
		assert.Equal(t, 1, fixture.hub.TestMailer.TotalSend(), "An email should have been sent")

		submitValue(fixture, t, resolveValue, setValue)
		waitForSystemAlert(time.Second)
		fixture.assertTriggered(t, false, "Alert should be untriggered")
		assert.Equal(t, 2, fixture.hub.TestMailer.TotalSend(), "A second email should have been sent for untriggering the alert")
	})
}

func setCPUAlertValue(info *system.Info, stats *system.Stats, value float64) {
	info.Cpu = value
	stats.Cpu = value
}

func setCPUStateAlertValue(_ *system.Info, stats *system.Stats, value []float64) {
	stats.CpuBreakdown = value
}

var cpuStateAlertTests = []struct {
	name     string
	trigger  []float64
	resolve  []float64
	baseline []float64
}{
	{"CPUIOWait", []float64{0, 0, 51, 0, 49}, []float64{0, 0, 48, 0, 52}, []float64{0, 0, 10, 0, 90}},
	{"CPUSteal", []float64{0, 0, 0, 51, 49}, []float64{0, 0, 0, 48, 52}, []float64{0, 0, 0, 10, 90}},
}

func setMemoryAlertValue(info *system.Info, stats *system.Stats, value float64) {
	info.MemPct = value
	stats.MemPct = value
}

func setDiskAlertValue(info *system.Info, stats *system.Stats, value float64) {
	info.DiskPct = value
	stats.DiskPct = value
}

func setInodesAlertValue(info *system.Info, stats *system.Stats, value float64) {
	info.InodesPct = value
	stats.InodesTotal = 100
	stats.InodesUsed = value
}

// setExtraFsInodesAlertValue keeps root usage low, so only the extra filesystem can trigger the alert.
func setExtraFsInodesAlertValue(info *system.Info, stats *system.Stats, value float64) {
	setInodesAlertValue(info, stats, 5)
	stats.ExtraFs = map[string]*system.FsStats{"data": {InodesTotal: 1000, InodesUsed: value * 10}}
}

func setBandwidthAlertValue(info *system.Info, stats *system.Stats, value [2]uint64) {
	info.BandwidthBytes = value[0] + value[1]
	stats.Bandwidth = value
}

func megabytesToBytes(mb uint64) uint64 {
	return mb * 1024 * 1024
}

func setGPUAlertValue(info *system.Info, stats *system.Stats, value float64) {
	info.GpuPct = value
	stats.GPUData = map[string]system.GPUData{
		"GPU0": {Usage: value},
	}
}

func setTemperatureAlertValue(info *system.Info, stats *system.Stats, value float64) {
	info.DashboardTemp = value
	stats.Temperatures = map[string]float64{
		"Temp0": value,
	}
}

// setGPUTemperatureAlertValue mirrors an agent with CPU sensors and an NVIDIA GPU:
// the dashboard temperature is the CPU's, the GPU only appears among the sensors.
func setGPUTemperatureAlertValue(info *system.Info, stats *system.Stats, value float64) {
	setTemperatureAlertValue(info, stats, 50)
	stats.Temperatures["GPU0"] = value
}

func setLoadAvgAlertValue(info *system.Info, stats *system.Stats, value [3]float64) {
	info.LoadAvg = value
	stats.LoadAvg = value
}

func setBatteryAlertValue(info *system.Info, stats *system.Stats, value [2]uint8) {
	info.Battery = value
	stats.Battery = value
}

func setPackageUpdateAlertValue(info *system.Info, _ *system.Stats, value []uint16) {
	info.PackageUpdates = value
}

func TestSystemAlertsOneMin(t *testing.T) {
	testOneMinuteSystemAlert(t, "CPU", 50, setCPUAlertValue, 51, 49)
	for _, test := range cpuStateAlertTests {
		t.Run(test.name, func(t *testing.T) {
			testOneMinuteSystemAlert(t, test.name, 50, setCPUStateAlertValue, test.trigger, test.resolve)
		})
	}
	testOneMinuteSystemAlert(t, "Memory", 50, setMemoryAlertValue, 51, 49)
	testOneMinuteSystemAlert(t, "Disk", 50, setDiskAlertValue, 51, 49)
	testOneMinuteSystemAlert(t, "Inodes", 50, setInodesAlertValue, 51, 49)
	testOneMinuteSystemAlert(t, "Bandwidth", 50, setBandwidthAlertValue, [2]uint64{megabytesToBytes(26), megabytesToBytes(25)}, [2]uint64{megabytesToBytes(25), megabytesToBytes(24)})
	testOneMinuteSystemAlert(t, "GPU", 50, setGPUAlertValue, 51, 49)
	testOneMinuteSystemAlert(t, "Temperature", 70, setTemperatureAlertValue, 71, 69)
	testOneMinuteSystemAlert(t, "Temperature", 70, setGPUTemperatureAlertValue, 71, 69)
	testOneMinuteSystemAlert(t, "LoadAvg1", 4, setLoadAvgAlertValue, [3]float64{4.1, 0, 0}, [3]float64{3.9, 0, 0})
	testOneMinuteSystemAlert(t, "LoadAvg5", 4, setLoadAvgAlertValue, [3]float64{0, 4.1, 0}, [3]float64{0, 3.9, 0})
	testOneMinuteSystemAlert(t, "LoadAvg15", 4, setLoadAvgAlertValue, [3]float64{0, 0, 4.1}, [3]float64{0, 0, 3.9})
	testOneMinuteSystemAlert(t, "Battery", 20, setBatteryAlertValue, [2]uint8{0, 1}, [2]uint8{21, 0})
}

func TestPackageUpdatesImmediateAlert(t *testing.T) {
	fixture := newSystemAlertTestFixture(t, "PackageUpdates", 0, 0)
	defer fixture.cleanup()

	synctest.Test(t, func(t *testing.T) {
		submitValue(fixture, t, []uint16{3}, setPackageUpdateAlertValue)
		waitForSystemAlert(time.Second)
		fixture.assertTriggered(t, true, "A zero-minute alert should trigger immediately")
		assert.Equal(t, 1, fixture.hub.TestMailer.TotalSend(), "An email should be sent immediately")

		submitValue(fixture, t, []uint16{3}, setPackageUpdateAlertValue)
		waitForSystemAlert(time.Second)
		assert.Equal(t, 1, fixture.hub.TestMailer.TotalSend(), "Repeated observations should not notify again")

		submitValue(fixture, t, []uint16{0}, setPackageUpdateAlertValue)
		waitForSystemAlert(time.Second)
		fixture.assertTriggered(t, false, "The alert should resolve when no updates remain")
		assert.Equal(t, 2, fixture.hub.TestMailer.TotalSend(), "A recovery email should be sent")
	})
}

func TestPackageUpdatesDelayedAlert(t *testing.T) {
	fixture := newSystemAlertTestFixture(t, "PackageUpdates", 2, 0)
	defer fixture.cleanup()

	synctest.Test(t, func(t *testing.T) {
		submitValue(fixture, t, []uint16{3}, setPackageUpdateAlertValue)
		waitForSystemAlert(time.Minute + time.Second)
		fixture.assertTriggered(t, false, "A delayed alert should not trigger before its duration")
		assert.Zero(t, fixture.hub.TestMailer.TotalSend(), "No email should be sent before the duration")

		waitForSystemAlert(time.Minute)
		submitValue(fixture, t, []uint16{3}, setPackageUpdateAlertValue)
		waitForSystemAlert(time.Second)
		fixture.assertTriggered(t, true, "A delayed alert should trigger after its duration")
		assert.Equal(t, 1, fixture.hub.TestMailer.TotalSend(), "An email should be sent after the duration")

		submitValue(fixture, t, []uint16{3}, setPackageUpdateAlertValue)
		waitForSystemAlert(time.Second)
		assert.Equal(t, 1, fixture.hub.TestMailer.TotalSend(), "Repeated observations should not notify again")

		submitValue(fixture, t, []uint16{0}, setPackageUpdateAlertValue)
		waitForSystemAlert(time.Second)
		fixture.assertTriggered(t, false, "The delayed alert should resolve")
		assert.Equal(t, 2, fixture.hub.TestMailer.TotalSend(), "A recovery email should be sent")
	})
}

// Triggering must go through the record API so the alert history hooks run,
// and must leave pending_since empty rather than storing a zero time string.
func TestPackageUpdatesRecordsAlertHistory(t *testing.T) {
	fixture := newSystemAlertTestFixture(t, "PackageUpdates", 0, 0)
	defer fixture.cleanup()

	synctest.Test(t, func(t *testing.T) {
		submitValue(fixture, t, []uint16{3}, setPackageUpdateAlertValue)
		waitForSystemAlert(time.Second)
		fixture.assertTriggered(t, true, "The alert should trigger when updates are reported")

		history, err := fixture.hub.FindAllRecords("alerts_history", dbx.HashExp{"alert_id": fixture.alertID})
		require.NoError(t, err)
		require.Len(t, history, 1, "Triggering should create an alert history record")
		assert.True(t, history[0].GetDateTime("resolved").IsZero(), "The history record should be open")

		var stored struct {
			PendingSince string `db:"pending_since"`
		}
		require.NoError(t, fixture.hub.DB().NewQuery("SELECT pending_since FROM alerts WHERE id = {:id}").
			Bind(dbx.Params{"id": fixture.alertID}).One(&stored))
		assert.Empty(t, stored.PendingSince, "A claimed alert should clear pending_since")

		submitValue(fixture, t, []uint16{0}, setPackageUpdateAlertValue)
		waitForSystemAlert(time.Second)
		history, err = fixture.hub.FindAllRecords("alerts_history", dbx.HashExp{"alert_id": fixture.alertID})
		require.NoError(t, err)
		require.Len(t, history, 1)
		assert.False(t, history[0].GetDateTime("resolved").IsZero(), "Resolving should close the history record")
	})
}

// Pending updates don't go away while the agent is unreachable, so a brief outage
// must not restart a long alert duration.
func TestPackageUpdatesSystemDownKeepsPending(t *testing.T) {
	fixture := newSystemAlertTestFixture(t, "PackageUpdates", 60, 0)
	defer fixture.cleanup()

	data := createCombinedData([]uint16{3}, setPackageUpdateAlertValue)
	require.NoError(t, fixture.hub.GetAlertManager().HandlePackageUpdateAlerts(fixture.system, data))
	pendingBefore, err := fixture.hub.FindRecordById("alerts", fixture.alertID)
	require.NoError(t, err)
	require.False(t, pendingBefore.GetDateTime("pending_since").IsZero(), "Updates should start the pending duration")

	fixture.system.Set("status", "down")
	require.NoError(t, fixture.hub.Save(fixture.system))

	pendingAfter, err := fixture.hub.FindRecordById("alerts", fixture.alertID)
	require.NoError(t, err)
	assert.Equal(t, pendingBefore.GetDateTime("pending_since"), pendingAfter.GetDateTime("pending_since"),
		"A system going down should keep the pending duration")
}

func TestPackageUpdatesMissingDataDoesNotResolveAlert(t *testing.T) {
	fixture := newSystemAlertTestFixture(t, "PackageUpdates", 0, 0)
	defer fixture.cleanup()

	synctest.Test(t, func(t *testing.T) {
		submitValue(fixture, t, []uint16{3}, setPackageUpdateAlertValue)
		waitForSystemAlert(time.Second)
		fixture.assertTriggered(t, true, "The alert should trigger when updates are reported")

		submitValue(fixture, t, []uint16(nil), setPackageUpdateAlertValue)
		waitForSystemAlert(time.Second)
		fixture.assertTriggered(t, true, "Missing update data must not resolve the alert")
		assert.Equal(t, 1, fixture.hub.TestMailer.TotalSend(), "Missing update data should not send a recovery email")
	})
}

func TestPackageUpdatesConcurrentObservationsNotifyOnce(t *testing.T) {
	fixture := newSystemAlertTestFixture(t, "PackageUpdates", 0, 0)
	defer fixture.cleanup()

	data := createCombinedData([]uint16{3}, setPackageUpdateAlertValue)
	var wg sync.WaitGroup
	errs := make(chan error, 8)
	for range 8 {
		wg.Add(1)
		go func() {
			defer wg.Done()
			errs <- fixture.hub.GetAlertManager().HandlePackageUpdateAlerts(fixture.system, data)
		}()
	}
	wg.Wait()
	close(errs)
	for err := range errs {
		require.NoError(t, err)
	}

	fixture.assertTriggered(t, true, "Concurrent observations should trigger the alert")
	assert.Equal(t, 1, fixture.hub.TestMailer.TotalSend(), "Concurrent observations should send one email")
}

func TestPackageUpdatesPreservesPendingSinceAcrossManagerRestart(t *testing.T) {
	fixture := newSystemAlertTestFixture(t, "PackageUpdates", 2, 0)
	defer fixture.cleanup()

	synctest.Test(t, func(t *testing.T) {
		data := createCombinedData([]uint16{3}, setPackageUpdateAlertValue)
		require.NoError(t, fixture.hub.GetAlertManager().HandlePackageUpdateAlerts(fixture.system, data))
		waitForSystemAlert(time.Minute + time.Second)

		restarted := alerts.NewTestAlertManagerWithoutWorker(fixture.hub)
		defer restarted.Stop()
		require.NoError(t, restarted.HandlePackageUpdateAlerts(fixture.system, data))
		fixture.assertTriggered(t, false, "A restarted manager should preserve the pending delay")

		waitForSystemAlert(time.Minute)
		require.NoError(t, restarted.HandlePackageUpdateAlerts(fixture.system, data))
		fixture.assertTriggered(t, true, "The original pending timestamp should be preserved")
		assert.Equal(t, 1, fixture.hub.TestMailer.TotalSend(), "An email should be sent after the original duration")
	})
}

func TestPackageUpdatesAlertSchema(t *testing.T) {
	hub, _ := beszelTests.GetHubWithUser(t)
	defer hub.Cleanup()

	collection, err := hub.FindCollectionByNameOrId("alerts")
	require.NoError(t, err)
	nameField, ok := collection.Fields.GetByName("name").(*core.SelectField)
	require.True(t, ok)
	assert.Contains(t, nameField.Values, "PackageUpdates")

	minField, ok := collection.Fields.GetByName("min").(*core.NumberField)
	require.True(t, ok)
	require.NotNil(t, minField.Min)
	require.NotNil(t, minField.Max)
	assert.Equal(t, float64(0), *minField.Min)
	assert.Equal(t, float64(43200), *minField.Max)

}

func TestSystemAlertsTwoMin(t *testing.T) {
	testMultiMinuteSystemAlert(t, "CPU", 50, 2, setCPUAlertValue, 10, 51, 48)
	for _, test := range cpuStateAlertTests {
		t.Run(test.name, func(t *testing.T) {
			testMultiMinuteSystemAlert(t, test.name, 50, 2, setCPUStateAlertValue, test.baseline, test.trigger, test.resolve)
		})
	}
	testMultiMinuteSystemAlert(t, "Memory", 50, 2, setMemoryAlertValue, 10, 51, 48)
	testMultiMinuteSystemAlert(t, "Disk", 50, 2, setDiskAlertValue, 10, 51, 48)
	testMultiMinuteSystemAlert(t, "Inodes", 50, 2, setInodesAlertValue, 10, 51, 48)
	testMultiMinuteSystemAlert(t, "Inodes", 50, 2, setExtraFsInodesAlertValue, 10, 51, 48)
	testMultiMinuteSystemAlert(t, "Bandwidth", 50, 2, setBandwidthAlertValue, [2]uint64{megabytesToBytes(10), megabytesToBytes(10)}, [2]uint64{megabytesToBytes(26), megabytesToBytes(25)}, [2]uint64{megabytesToBytes(10), megabytesToBytes(10)})
	testMultiMinuteSystemAlert(t, "GPU", 50, 2, setGPUAlertValue, 10, 51, 48)
	testMultiMinuteSystemAlert(t, "Temperature", 70, 2, setTemperatureAlertValue, 10, 71, 67)
	testMultiMinuteSystemAlert(t, "Temperature", 70, 2, setGPUTemperatureAlertValue, 10, 71, 67)
	testMultiMinuteSystemAlert(t, "LoadAvg1", 4, 2, setLoadAvgAlertValue, [3]float64{0, 0, 0}, [3]float64{4.1, 0, 0}, [3]float64{3.5, 0, 0})
	testMultiMinuteSystemAlert(t, "LoadAvg5", 4, 2, setLoadAvgAlertValue, [3]float64{0, 2, 0}, [3]float64{0, 4.1, 0}, [3]float64{0, 3.5, 0})
	testMultiMinuteSystemAlert(t, "LoadAvg15", 4, 2, setLoadAvgAlertValue, [3]float64{0, 0, 2}, [3]float64{0, 0, 4.1}, [3]float64{0, 0, 3.5})
	testMultiMinuteSystemAlert(t, "Battery", 20, 2, setBatteryAlertValue, [2]uint8{21, 0}, [2]uint8{19, 0}, [2]uint8{25, 1})
}

func TestCPUStateAlertWithoutBreakdown(t *testing.T) {
	fixture := newSystemAlertTestFixture(t, "CPUSteal", 1, 1)
	defer fixture.cleanup()

	synctest.Test(t, func(t *testing.T) {
		submitValue(fixture, t, []float64(nil), setCPUStateAlertValue)
		submitValue(fixture, t, []float64{0, 0, 0, 0, 0}, setCPUStateAlertValue)
		waitForSystemAlert(time.Second)

		fixture.assertTriggered(t, false, "Alert should ignore missing CPU breakdown data")
		assert.Zero(t, fixture.hub.TestMailer.TotalSend(), "No email should be sent without CPU breakdown data")
	})
}

// TestSystemAlertsOneMinDescriptor checks that one-minute Temperature, Disk and Inodes
// notifications name the sensor or disk over the threshold, like the averaged path.
func TestSystemAlertsOneMinDescriptor(t *testing.T) {
	tests := []struct {
		name      string
		alertName string
		data      system.CombinedData
		want      string
	}{
		{
			name:      "temperature from a sensor left out of the dashboard",
			alertName: "Temperature",
			data: system.CombinedData{
				Info:  system.Info{DashboardTemp: 50},
				Stats: system.Stats{Temperatures: map[string]float64{"cpu_temp": 50, "GPU0": 90}},
			},
			want: "Highest sensor GPU0 averaged 90.00°C",
		},
		{
			name:      "temperature from the dashboard sensor",
			alertName: "Temperature",
			data: system.CombinedData{
				Info:  system.Info{DashboardTemp: 90},
				Stats: system.Stats{Temperatures: map[string]float64{"cpu_temp": 90, "nvme": 40}},
			},
			want: "Highest sensor cpu_temp averaged 90.00°C",
		},
		{
			name:      "root disk",
			alertName: "Disk",
			data: system.CombinedData{
				Info:  system.Info{DiskPct: 90},
				Stats: system.Stats{ExtraFs: map[string]*system.FsStats{"data": {DiskTotal: 100, DiskUsed: 40}}},
			},
			want: "Usage of root averaged 90.00%",
		},
		{
			name:      "extra filesystem",
			alertName: "Disk",
			data: system.CombinedData{
				Info:  system.Info{DiskPct: 30},
				Stats: system.Stats{ExtraFs: map[string]*system.FsStats{"data": {DiskTotal: 100, DiskUsed: 90}}},
			},
			want: "Usage of data averaged 90.00%",
		},
		{
			name:      "root inodes",
			alertName: "Inodes",
			data: system.CombinedData{
				Info:  system.Info{InodesPct: 90},
				Stats: system.Stats{ExtraFs: map[string]*system.FsStats{"data": {InodesTotal: 100, InodesUsed: 40}}},
			},
			want: "Inode usage of root averaged 90.00%",
		},
		{
			name:      "extra filesystem inodes",
			alertName: "Inodes",
			data: system.CombinedData{
				Info:  system.Info{InodesPct: 30},
				Stats: system.Stats{ExtraFs: map[string]*system.FsStats{"data": {InodesTotal: 100, InodesUsed: 90}}},
			},
			want: "Inode usage of data averaged 90.00%",
		},
		{
			name:      "zfs pool with a display name",
			alertName: "Disk",
			data: system.CombinedData{
				Info:  system.Info{DiskPct: 30},
				Stats: system.Stats{ZfsPools: map[string]*system.ZfsPool{"tank": {DisplayName: "Tank", Total: 100, Used: 90}}},
			},
			want: "Usage of storage pool Tank averaged 90.00%",
		},
		{
			name:      "zfs pool without a display name",
			alertName: "Disk",
			data: system.CombinedData{
				Info:  system.Info{DiskPct: 30},
				Stats: system.Stats{ZfsPools: map[string]*system.ZfsPool{"tank": {Total: 100, Used: 90}}},
			},
			want: "Usage of storage pool tank averaged 90.00%",
		},
	}

	for _, tt := range tests {
		t.Run(tt.name, func(t *testing.T) {
			fixture := newSystemAlertTestFixture(t, tt.alertName, 1, 80)
			defer fixture.cleanup()

			synctest.Test(t, func(t *testing.T) {
				require.NoError(t, fixture.submit(&tt.data))
				waitForSystemAlert(time.Second)

				fixture.assertTriggered(t, true, "Alert should be triggered")
				messages := fixture.hub.TestMailer.Messages()
				require.Len(t, messages, 1)
				assert.Contains(t, messages[0].Text, tt.want)

				waitForSystemAlert(time.Minute)
			})
		})
	}
}

// An extra filesystem that reports a total size of 0 must not produce an
// +Inf usage percentage and trigger the Disk alert.
func TestDiskAlertIgnoresExtraFsWithZeroTotal(t *testing.T) {
	fixture := newSystemAlertTestFixture(t, "Disk", 1, 80)
	defer fixture.cleanup()

	setValue := func(info *system.Info, stats *system.Stats, _ bool) {
		info.DiskPct = 30
		stats.DiskPct = 30
		stats.ExtraFs = map[string]*system.FsStats{
			"/mnt/empty": {DiskTotal: 0, DiskUsed: 5},
		}
	}

	synctest.Test(t, func(t *testing.T) {
		submitValue(fixture, t, true, setValue)
		waitForSystemAlert(time.Second)

		fixture.assertTriggered(t, false, "Alert should not be triggered by an extra filesystem with zero total")
		assert.Equal(t, 0, fixture.hub.TestMailer.TotalSend(), "No email should have been sent")

		waitForSystemAlert(time.Minute)
	})
}

func TestTemperatureAlertUsesUserUnit(t *testing.T) {
	tests := []struct {
		name     string
		unitTemp string
		want     string
	}{
		{"celsius by default", ``, "averaged 71.00°C"},
		{"fahrenheit from the settings form", `,"unitTemp":"3"`, "averaged 159.80°F"},
		{"fahrenheit stored as a number", `,"unitTemp":3`, "averaged 159.80°F"},
		{"celsius selected", `,"unitTemp":"2"`, "averaged 71.00°C"},
	}
	for _, test := range tests {
		t.Run(test.name, func(t *testing.T) {
			fixture := newSystemAlertTestFixture(t, "Temperature", 1, 70)
			defer fixture.cleanup()

			alertRecord, err := fixture.hub.FindRecordById("alerts", fixture.alertID)
			require.NoError(t, err)
			userSettings, err := fixture.hub.FindFirstRecordByFilter("user_settings", "user={:user}", map[string]any{"user": alertRecord.GetString("user")})
			require.NoError(t, err)
			userSettings.Set("settings", `{"emails":["test@example.com"],"webhooks":[]`+test.unitTemp+`}`)
			require.NoError(t, fixture.hub.Save(userSettings))

			synctest.Test(t, func(t *testing.T) {
				submitValue(fixture, t, 71, setTemperatureAlertValue)
				waitForSystemAlert(time.Second)

				require.Equal(t, 1, fixture.hub.TestMailer.TotalSend())
				assert.Contains(t, fixture.hub.TestMailer.LastMessage().Text, test.want)

				waitForSystemAlert(time.Minute)
			})
		})
	}
}

// After a hub restart, systems are still marked up but have no data yet. Editing one
// then (e.g. its tags) must not resolve its active alerts.
func TestSystemEditBeforeFirstDataKeepsAlertTriggered(t *testing.T) {
	fixture := newSystemAlertTestFixture(t, "Memory", 1, 50)
	defer fixture.cleanup()

	alertRecord, err := fixture.hub.FindRecordById("alerts", fixture.alertID)
	require.NoError(t, err)
	alertRecord.Set("triggered", true)
	require.NoError(t, fixture.hub.Save(alertRecord))

	systemRecord, err := fixture.hub.FindRecordById("systems", alertRecord.GetString("system"))
	require.NoError(t, err)
	require.Equal(t, "up", systemRecord.GetString("status"))

	synctest.Test(t, func(t *testing.T) {
		systemRecord.Set("tags", []string{"prod"})
		require.NoError(t, fixture.hub.Save(systemRecord))
		waitForSystemAlert(time.Second)
		fixture.assertTriggered(t, true, "Alert should stay triggered until the system reports data")

		submitValue(fixture, t, 10.0, func(info *system.Info, _ *system.Stats, value float64) { info.MemPct = value })
		waitForSystemAlert(time.Second)
		fixture.assertTriggered(t, false, "Alert should be resolved by reported data")
	})
}
