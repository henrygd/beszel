package alerts

import (
	"errors"
	"fmt"
	"time"

	"ganigeorgiev.com/pocketbase/pocketbase/core"
)

// alertNameReboot is the alerts.name value for the system reboot alert.
const alertNameReboot = "Reboot"

// HandleRebootAlert notifies subscribers that a system rebooted.
func (am *AlertManager) HandleRebootAlert(systemRecord *core.Record) error {
	alerts := am.alertsCache.GetAlertsByName(systemRecord.Id, alertNameReboot)
	if len(alerts) == 0 {
		return nil
	}
	historyCollection, err := am.hub.FindCachedCollectionByNameOrId("alerts_history")
	if err != nil {
		return err
	}

	systemName := systemRecord.GetString("name")
	message := fmt.Sprintf("System rebooted: %s", systemName)
	now := time.Now().UTC()

	var errs []error
	for _, alertData := range alerts {
		// Stored subscriptions may outlive system access.
		if !userHasSystem(am.hub, alertData.UserID, systemRecord.Id) {
			continue
		}
		// A reboot is a point-in-time event, so its history starts out resolved.
		history := core.NewRecord(historyCollection)
		history.Set("alert_id", alertData.Id)
		history.Set("user", alertData.UserID)
		history.Set("system", systemRecord.Id)
		history.Set("name", alertNameReboot)
		history.Set("value", 0)
		history.Set("resolved", now)
		if err := am.hub.Save(history); err != nil {
			errs = append(errs, fmt.Errorf("save reboot alert history: %w", err))
		}
		if err := am.SendAlert(AlertMessageData{
			UserID:   alertData.UserID,
			SystemID: systemRecord.Id,
			Title:    message + " \U0001F504",
			Message:  message,
			Link:     am.hub.MakeLink("system", systemRecord.Id),
			LinkText: "View " + systemName,
		}); err != nil {
			errs = append(errs, fmt.Errorf("send reboot alert: %w", err))
		}
	}
	return errors.Join(errs...)
}
