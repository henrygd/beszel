package alerts

import (
	"errors"
	"fmt"
	"sync"
	"time"

	"ganigeorgiev.com/pocketbase/pocketbase/core"
	"github.com/henrygd/beszel/internal/entities/system"
)

const packageUpdateAlertName = "PackageUpdates"

// HandlePackageUpdateAlerts sends an alert when pending package updates remain
// available for the configured duration. The pending timestamp is persisted so
// the duration survives hub restarts.
func (am *AlertManager) HandlePackageUpdateAlerts(systemRecord *core.Record, data *system.CombinedData) error {
	if data == nil {
		return nil
	}
	alerts := am.alertsCache.GetAlertsByName(systemRecord.Id, packageUpdateAlertName)
	if len(alerts) == 0 {
		return nil
	}
	// An omitted field means the agent has not completed a package update check
	// or does not support it; it must not resolve an existing alert.
	if len(data.Info.PackageUpdates) == 0 {
		return nil
	}

	updateCount := int(data.Info.PackageUpdates[0])
	now := time.Now().UTC()
	var result error
	for _, alertData := range alerts {
		if err := am.handlePackageUpdateAlert(systemRecord, alertData, updateCount, now); err != nil {
			result = errors.Join(result, err)
		}
	}
	return result
}

// handlePackageUpdateAlert evaluates one alert. System updates and edits of the
// system record both run alerts, so checks of the same alert can overlap; the
// lock keeps them from sending the alert twice.
func (am *AlertManager) handlePackageUpdateAlert(systemRecord *core.Record, alertData CachedAlertData, updateCount int, now time.Time) error {
	lockValue, _ := am.packageLocks.LoadOrStore(alertData.Id, &sync.Mutex{})
	lock := lockValue.(*sync.Mutex)
	lock.Lock()
	defer lock.Unlock()

	if updateCount == 0 {
		if err := am.clearPendingAlert(alertData); err != nil {
			return err
		}
		if !alertData.Triggered {
			return nil
		}
		return am.sendPackageUpdateAlert(systemRecord, alertData, 0, false)
	}

	if alertData.Triggered {
		return nil
	}
	if alertData.PendingSince.IsZero() {
		pendingSince, err := am.setPendingAlert(alertData, now)
		if err != nil || pendingSince.IsZero() {
			return err
		}
		// the claim checks this generation against the stored value
		alertData.PendingSince = pendingSince
	}
	if min := time.Duration(alertData.Min) * time.Minute; now.Before(alertData.PendingSince.Add(min)) {
		return nil
	}
	claimed, err := am.claimPendingAlert(alertData)
	if err != nil || !claimed {
		return err
	}
	return am.sendPackageUpdateAlert(systemRecord, alertData, updateCount, true)
}

func (am *AlertManager) sendPackageUpdateAlert(systemRecord *core.Record, alertData CachedAlertData, count int, triggered bool) error {
	if !triggered {
		if err := am.setAlertTriggered(alertData, false); err != nil {
			return err
		}
	}
	systemName := systemRecord.GetString("name")
	title := fmt.Sprintf("%s has pending package updates", systemName)
	updateLabel := "package updates"
	if count == 1 {
		updateLabel = "package update"
	}
	verb := "are"
	if count == 1 {
		verb = "is"
	}
	message := fmt.Sprintf("%d %s %s available.", count, updateLabel, verb)
	if !triggered {
		title = fmt.Sprintf("%s package updates resolved", systemName)
		message = "No package updates are available."
	}
	return am.SendAlert(AlertMessageData{
		UserID:   alertData.UserID,
		SystemID: systemRecord.Id,
		Title:    title,
		Message:  message,
		Link:     am.hub.MakeLink("system", systemRecord.Id),
		LinkText: "View " + systemName,
	})
}
