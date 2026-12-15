package hub

import (
	"net/http"
	"strconv"
	"strings"

	"ganigeorgiev.com/pocketbase/pocketbase/core"
	"github.com/henrygd/beszel/internal/entities/speedtest"
	"github.com/henrygd/beszel/internal/hub/systems"
)

// generateSpeedtestID creates a stable hash ID for a speedtest based on its system,
// provider, server and interface. The default interface is left out of the hash,
// and so is the default provider, which keeps the IDs of Ookla speedtests stable.
func generateSpeedtestID(systemID string, config speedtest.Config) string {
	parts := []string{systemID, "speedtest", strconv.FormatUint(uint64(config.ServerID), 10)}
	if config.Interface != "" {
		parts = append(parts, config.Interface)
	}
	if provider := speedtest.NormalizeProvider(config.Provider); provider != speedtest.ProviderOokla {
		parts = append(parts, "provider="+provider)
	}
	return systems.MakeStableHashId(parts...)
}

// errDuplicateSpeedtest is returned when a system already has a speedtest for the chosen provider, server and interface.
const errDuplicateSpeedtest = "This system already has a speedtest for this server and interface."

// validateSpeedtestSchedule returns a bad request error if the record's schedule is invalid.
func validateSpeedtestSchedule(e *core.RecordRequestEvent) error {
	if err := speedtest.ValidateSchedule(e.Record.GetString("schedule")); err != nil {
		return e.BadRequestError("Invalid schedule: "+err.Error()+".", nil)
	}
	return nil
}

// speedtestExists reports whether a speedtest record with the given ID exists.
func speedtestExists(app core.App, id string) bool {
	_, err := app.FindRecordById("speedtests", id)
	return err == nil
}

// bindSpeedtestsEvents keeps speedtest records and agent speedtest state in sync.
func bindSpeedtestsEvents(hub *Hub) {
	// on create, normalize the provider, interface and schedule and make sure the id is set to a stable hash
	hub.OnRecordCreate("speedtests").BindFunc(func(e *core.RecordEvent) error {
		config := speedtestConfigFromRecord(e.Record)
		e.Record.Set("provider", config.Provider)
		e.Record.Set("interface", config.Interface)
		e.Record.Set("schedule", config.Schedule)
		e.Record.Set("id", generateSpeedtestID(e.Record.GetString("system"), config))
		return e.Next()
	})

	// reject API creates with an invalid schedule or that duplicate an existing speedtest with a clear message
	hub.OnRecordCreateRequest("speedtests").BindFunc(func(e *core.RecordRequestEvent) error {
		if err := validateSpeedtestSchedule(e); err != nil {
			return err
		}
		ID := generateSpeedtestID(e.Record.GetString("system"), speedtestConfigFromRecord(e.Record))
		if speedtestExists(e.App, ID) {
			return e.BadRequestError(errDuplicateSpeedtest, nil)
		}
		return e.Next()
	})

	// sync speedtest to agent on creation. It first runs when its schedule is due,
	// not right away, so a schedule like "15 1 * * *" only ever runs at 01:15.
	hub.OnRecordAfterCreateSuccess("speedtests").BindFunc(func(e *core.RecordEvent) error {
		if err := e.Next(); err != nil {
			return err
		}
		if !e.Record.GetBool("enabled") {
			return nil
		}
		// Paused systems may be absent from the manager; their speedtests sync when they reconnect.
		system, err := hub.sm.GetSystem(e.Record.GetString("system"))
		if err == nil && system.GetStatus() == "up" {
			go func() {
				if err := hub.upsertSpeedtest(e.Record, false); err != nil {
					hub.Logger().Warn("failed to sync new speedtest", "system", system.Id, "speedtest", e.Record.Id, "err", err)
				}
			}()
		}
		return nil
	})

	// On API update requests, if the system, provider, server or interface changed, replace the
	// record so its ID stays a stable hash. Otherwise, update the speedtest on the agent.
	hub.OnRecordUpdateRequest("speedtests").BindFunc(func(e *core.RecordRequestEvent) error {
		systemID := e.Record.GetString("system")
		if systemID != e.Record.Original().GetString("system") {
			if err := checkTargetSystemAccess(e, systemID); err != nil {
				return err
			}
		}
		if err := validateSpeedtestSchedule(e); err != nil {
			return err
		}
		config := speedtestConfigFromRecord(e.Record)
		e.Record.Set("provider", config.Provider)
		e.Record.Set("interface", config.Interface)
		e.Record.Set("schedule", config.Schedule)
		ID := generateSpeedtestID(systemID, config)
		if ID != e.Record.Id {
			if speedtestExists(e.App, ID) {
				return e.BadRequestError(errDuplicateSpeedtest, nil)
			}
			newRecord := copySpeedtestToNewRecord(e.Record, ID)
			return e.App.RunInTransaction(func(tx core.App) error {
				if err := tx.Delete(e.Record); err != nil {
					return err
				}
				return tx.Save(newRecord)
			})
		}
		if err := e.Next(); err != nil {
			return err
		}
		// Sync in the background: batch requests run inside a transaction holding the only
		// write connection, so waiting for the agent here would block all other writes.
		record := e.Record
		go func() {
			var err error
			if record.GetBool("enabled") {
				// Resuming a paused speedtest waits for its schedule too.
				err = hub.upsertSpeedtest(record, false)
			} else {
				err = hub.deleteSpeedtest(record)
			}
			if err != nil {
				hub.Logger().Warn("failed to sync updated speedtest", "system", systemID, "speedtest", record.Id, "err", err)
			}
		}()
		return nil
	})

	// sync speedtest to agent on delete
	hub.OnRecordAfterDeleteSuccess("speedtests").BindFunc(func(e *core.RecordEvent) error {
		if err := hub.deleteSpeedtest(e.Record); err != nil {
			hub.Logger().Warn("failed to delete speedtest on agent", "system", e.Record.Original().GetString("system"), "speedtest", e.Record.Id, "err", err)
		}
		return e.Next()
	})
}

// speedtestConfigFromRecord builds a speedtest config from a speedtests record.
func speedtestConfigFromRecord(record *core.Record) speedtest.Config {
	return speedtest.Config{
		ID:        record.Id,
		ServerID:  uint32(max(record.GetInt("server_id"), 0)),
		Schedule:  speedtest.NormalizeSchedule(record.GetString("schedule")),
		Interface: strings.TrimSpace(record.GetString("interface")),
		Provider:  speedtest.NormalizeProvider(record.GetString("provider")),
	}
}

// copySpeedtestToNewRecord creates a new record with the old record's settings. It is used
// when the system, provider, server or interface changes, since those are part of the record ID.
func copySpeedtestToNewRecord(oldRecord *core.Record, newID string) *core.Record {
	newRecord := core.NewRecord(oldRecord.Collection())
	newRecord.Id = newID
	for _, field := range []string{"system", "provider", "server_id", "server_name", "server_location", "interface", "schedule", "enabled"} {
		newRecord.Set(field, oldRecord.Get(field))
	}
	return newRecord
}

// upsertSpeedtest creates or updates the record's speedtest on its system's agent.
func (h *Hub) upsertSpeedtest(record *core.Record, runNow bool) error {
	system, err := h.sm.GetSystem(record.GetString("system"))
	if err != nil {
		return err
	}
	return system.UpsertSpeedtest(speedtestConfigFromRecord(record), runNow)
}

// runSpeedtest handles POST /api/beszel/speedtest/run requests. It starts a run
// in the background; the result arrives with the agent's next stats.
func (h *Hub) runSpeedtest(e *core.RequestEvent) error {
	id := e.Request.URL.Query().Get("id")
	if id == "" {
		return e.BadRequestError("Invalid id parameter", nil)
	}
	record, err := e.App.FindRecordById("speedtests", id)
	if err != nil {
		return e.NotFoundError("", nil)
	}
	system, err := h.sm.GetSystem(record.GetString("system"))
	if err != nil || !system.HasUser(e.App, e.Auth) {
		return e.NotFoundError("", nil)
	}
	// Paused speedtests have no task on the agent, and running one would schedule it.
	if !record.GetBool("enabled") {
		return e.BadRequestError("Speedtest is paused.", nil)
	}
	if system.GetStatus() != "up" {
		return e.BadRequestError("System is not connected.", nil)
	}
	if err := h.upsertSpeedtest(record, true); err != nil {
		return e.InternalServerError("", err)
	}
	return e.JSON(http.StatusOK, map[string]string{"status": "ok"})
}

// deleteSpeedtest removes the record's speedtest from its system's agent.
func (h *Hub) deleteSpeedtest(record *core.Record) error {
	// Use the persisted system: a pending request may have changed the record's system,
	// but the agent that holds the speedtest is the one it was last saved with.
	system, err := h.sm.GetSystem(record.Original().GetString("system"))
	if err != nil {
		return err
	}
	return system.DeleteSpeedtest(record.Id)
}
