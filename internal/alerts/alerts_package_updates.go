package alerts

import (
	"fmt"

	"ganigeorgiev.com/pocketbase/pocketbase/core"
	"github.com/henrygd/beszel/internal/entities/system"
)

const packageUpdateAlertName = "PackageUpdates"

// Update types a package update alert can watch, stored in the alert's value.
const (
	packageUpdatesAll      = 0 // normal and security updates
	packageUpdatesSecurity = 1
	packageUpdatesNormal   = 2 // updates that aren't security updates
)

// HandlePackageUpdateAlerts notifies when the agent reports pending package
// updates of the alert's type, and again when none remain.
func (am *AlertManager) HandlePackageUpdateAlerts(systemRecord *core.Record, data *system.CombinedData) error {
	alerts := am.alertsCache.GetAlertsByName(systemRecord.Id, packageUpdateAlertName)
	if len(alerts) == 0 || data == nil {
		return nil
	}
	systemName := systemRecord.GetString("name")
	for _, alertData := range alerts {
		mode := int(alertData.Value)
		count, ok := packageUpdateCount(data.Info.PackageUpdates, mode)
		// Unknown counts must not resolve an alert: the agent hasn't finished a
		// check yet, or its package manager doesn't report security updates.
		if !ok {
			continue
		}
		// Only notify on a change of state, so updates that stay pending don't
		// re-notify every update.
		triggered := count > 0
		if triggered == alertData.Triggered {
			continue
		}
		if err := am.sendPackageUpdateAlert(systemRecord.Id, systemName, alertData, mode, count); err != nil {
			am.hub.Logger().Error("Failed to send alert", "err", err)
		}
	}
	return nil
}

// packageUpdateCount returns the number of pending updates of the given type.
// counts is the agent's [total, security, ...]; security is missing when the
// package manager doesn't report it. It returns false if the count is unknown.
func packageUpdateCount(counts []uint16, mode int) (int, bool) {
	if len(counts) == 0 {
		return 0, false
	}
	if mode != packageUpdatesSecurity && mode != packageUpdatesNormal {
		// any other value counts all updates
		return int(counts[0]), true
	}
	if len(counts) < 2 {
		return 0, false
	}
	security := int(counts[1])
	if mode == packageUpdatesSecurity {
		return security, true
	}
	return max(int(counts[0])-security, 0), true
}

func (am *AlertManager) sendPackageUpdateAlert(systemID, systemName string, alertData CachedAlertData, mode, count int) error {
	triggered := count > 0
	// Update trigger state for alert record before sending alert
	if err := am.setAlertTriggered(alertData, triggered); err != nil {
		return err
	}

	kind := "package"
	switch mode {
	case packageUpdatesSecurity:
		kind = "security"
	case packageUpdatesNormal:
		kind = "non-security"
	}
	var title, message string
	if triggered {
		updates, verb := "updates", "are"
		if count == 1 {
			updates, verb = "update", "is"
		}
		title = fmt.Sprintf("%s has pending %s updates", systemName, kind)
		message = fmt.Sprintf("%d %s %s %s available on %s.", count, kind, updates, verb, systemName)
	} else {
		title = fmt.Sprintf("%s %s updates resolved", systemName, kind)
		message = fmt.Sprintf("No %s updates are available on %s.", kind, systemName)
	}
	return am.SendAlert(AlertMessageData{
		UserID:   alertData.UserID,
		SystemID: systemID,
		Title:    title,
		Message:  message,
		Link:     am.hub.MakeLink("system", systemID),
		LinkText: "View " + systemName,
	})
}
