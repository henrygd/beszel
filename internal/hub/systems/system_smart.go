package systems

import (
	"database/sql"
	"errors"
	"slices"
	"strings"
	"time"

	"ganigeorgiev.com/pocketbase/dbx"
	"ganigeorgiev.com/pocketbase/pocketbase/core"
	"github.com/henrygd/beszel/internal/entities/smart"
	"github.com/henrygd/beszel/internal/hub/utils"
)

type smartFetchState struct {
	LastAttempt int64
	Successful  bool
}

// FetchAndSaveSmartDevices fetches SMART data from the agent and saves it to the database
func (sys *System) FetchAndSaveSmartDevices() error {
	response, err := sys.FetchSmartDataFromAgent()
	if err != nil {
		sys.recordSmartFetchResult(err, 0)
		return err
	}
	// The fetch can take up to a minute, long enough for the system to be removed
	// or the hub to start shutting down, after which the database may be gone.
	if err := sys.contextErr(); err != nil {
		return err
	}
	// A panic while saving, such as one on malformed device data, still counts
	// as a failed fetch, so the cooldown holds instead of the next update
	// fetching from the agent again within a minute.
	err = utils.SafeCall("smart save", func() error {
		return sys.saveSmartDevices(response.Data, response.Complete)
	})
	// Shutdown can begin during the save, and then the app must be left alone.
	if sys.contextErr() != nil {
		return err
	}
	sys.recordSmartFetchResult(err, len(response.Data))
	return err
}

// recordSmartFetchResult stores a cooldown entry for the SMART interval and marks
// whether the last fetch produced any devices, so failed setup can retry on reconnect.
func (sys *System) recordSmartFetchResult(err error, deviceCount int) {
	if sys.manager == nil {
		return
	}
	interval := sys.smartFetchInterval()
	success := err == nil && deviceCount > 0
	if sys.manager.hub != nil {
		sys.manager.hub.Logger().Info("SMART fetch result", "system", sys.Id, "success", success, "devices", deviceCount, "interval", interval.String(), "err", err)
	}
	sys.manager.smartFetchMap.Set(sys.Id, smartFetchState{LastAttempt: time.Now().UnixMilli(), Successful: success}, interval+time.Minute)
}

// shouldFetchSmart returns true when there is no active SMART cooldown entry for this system.
func (sys *System) shouldFetchSmart() bool {
	if sys.manager == nil {
		return true
	}
	state, ok := sys.manager.smartFetchMap.GetOk(sys.Id)
	if !ok {
		return true
	}
	return !time.UnixMilli(state.LastAttempt).Add(sys.smartFetchInterval()).After(time.Now())
}

// smartFetchInterval returns the agent-provided SMART interval or the default when unset.
func (sys *System) smartFetchInterval() time.Duration {
	if sys.smartInterval > 0 {
		return sys.smartInterval
	}
	return time.Hour
}

// startBackgroundSmartFetch fetches and stores SMART data without blocking the
// update loop. The goroutine is detached, so a panic in it would take the whole
// hub down (#2154): the fetch can still be in flight when the app shuts down,
// after PocketBase has set its database handles to nil.
func (sys *System) startBackgroundSmartFetch() {
	utils.SafeGo("smart fetch", func() {
		defer sys.smartFetching.Store(false)
		_ = sys.FetchAndSaveSmartDevices()
	})
}

// saveSmartDevices saves SMART device data and, after a complete refresh,
// removes rows for devices that are no longer reported.
func (sys *System) saveSmartDevices(smartData map[string]smart.SmartData, complete bool) error {
	if len(smartData) == 0 {
		return nil
	}

	hub := sys.manager.hub
	collection, err := hub.FindCachedCollectionByNameOrId("smart_devices")
	if err != nil {
		return err
	}

	currentIDs := make(map[string]struct{}, len(smartData))
	for deviceKey := range smartData {
		currentIDs[MakeStableHashId(sys.Id, deviceKey)] = struct{}{}
	}

	err = hub.RunInTransaction(func(txApp core.App) error {
		if complete {
			existing, err := txApp.FindRecordsByFilter(
				collection,
				"system = {:system}",
				"",
				0,
				0,
				dbx.Params{"system": sys.Id},
			)
			if err != nil {
				return err
			}
			for _, record := range existing {
				if _, ok := currentIDs[record.Id]; ok {
					continue
				}
				if err := txApp.Delete(record); err != nil {
					return err
				}
			}
		}

		for deviceKey, device := range smartData {
			if err := sys.upsertSmartDeviceRecord(txApp, collection, deviceKey, device); err != nil {
				return err
			}
		}

		return nil
	})
	return err
}

func (sys *System) upsertSmartDeviceRecord(app core.App, collection *core.Collection, deviceKey string, device smart.SmartData) error {
	recordID := MakeStableHashId(sys.Id, deviceKey)

	record, err := app.FindRecordById(collection, recordID)
	if err != nil {
		if !errors.Is(err, sql.ErrNoRows) {
			return err
		}
		record = core.NewRecord(collection)
		record.Set("id", recordID)
	} else if record.GetString("system") != sys.Id {
		// ID collision with another system's device: never take it over.
		return nil
	}

	name := device.DiskName
	if name == "" {
		name = deviceKey
	}

	device.Attributes = slices.DeleteFunc(device.Attributes, func(a *smart.SmartAttribute) bool { return a == nil })
	powerOnHours, powerCycles := extractPowerMetrics(device.Attributes)
	record.Set("system", sys.Id)
	record.Set("name", name)
	record.Set("model", device.ModelName)
	record.Set("state", device.SmartStatus)
	record.Set("capacity", device.Capacity)
	record.Set("temp", device.Temperature)
	record.Set("firmware", device.FirmwareVersion)
	record.Set("serial", device.SerialNumber)
	record.Set("type", device.DiskType)
	record.Set("hours", powerOnHours)
	record.Set("cycles", powerCycles)
	record.Set("attributes", device.Attributes)

	return app.SaveNoValidate(record)
}

// extractPowerMetrics extracts power on hours and power cycles from SMART attributes
func extractPowerMetrics(attributes []*smart.SmartAttribute) (powerOnHours, powerCycles uint64) {
	for _, attr := range attributes {
		if attr == nil {
			continue
		}
		nameLower := strings.ToLower(attr.Name)
		if powerOnHours == 0 && (strings.Contains(nameLower, "poweronhours") || strings.Contains(nameLower, "power_on_hours")) {
			powerOnHours = attr.RawValue
		}
		if powerCycles == 0 && ((strings.Contains(nameLower, "power") && strings.Contains(nameLower, "cycle")) || strings.Contains(nameLower, "startstopcycles")) {
			powerCycles = attr.RawValue
		}
		if powerOnHours > 0 && powerCycles > 0 {
			break
		}
	}
	return
}
