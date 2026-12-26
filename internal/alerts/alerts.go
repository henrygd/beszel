// Package alerts handles alert management and delivery.
package alerts

import (
	"fmt"
	"net/mail"
	"net/url"
	"sync"
	"time"
	_ "time/tzdata"

	"ganigeorgiev.com/pocketbase/dbx"
	validation "ganigeorgiev.com/pocketbase/ozzo-validation/v4"
	"ganigeorgiev.com/pocketbase/pocketbase/core"
	"ganigeorgiev.com/pocketbase/pocketbase/tools/mailer"
	"github.com/henrygd/beszel/internal/email"
	"github.com/nicholas-fedor/shoutrrr"
)

type hubLike interface {
	core.App
	MakeLink(parts ...string) string
}

type AlertManager struct {
	hub             hubLike
	stopOnce        sync.Once
	pendingAlerts   sync.Map
	alertsCache     *AlertsCache
	networkMonitors *networkMonitorCache
}

type AlertMessageData struct {
	UserID   string
	SystemID string
	Title    string
	Message  string
	Link     string
	LinkText string
}

type UserNotificationSettings struct {
	Emails   []string `json:"emails"`
	Webhooks []string `json:"webhooks"`
}

type SystemAlertFsStats struct {
	DiskTotal   float64 `json:"d"`
	DiskUsed    float64 `json:"du"`
	InodesTotal float64 `json:"it"`
	InodesUsed  float64 `json:"iu"`
}

// Values pulled from system_stats.stats that are relevant to alerts.
type SystemAlertStats struct {
	Cpu          float64                       `json:"cpu"`
	CpuBreakdown []float64                     `json:"cpub"`
	Mem          float64                       `json:"mp"`
	Disk         float64                       `json:"dp"`
	InodesTotal  float64                       `json:"it"`
	InodesUsed   float64                       `json:"iu"`
	Bandwidth    [2]uint64                     `json:"b"`
	GPU          map[string]SystemAlertGPUData `json:"g"`
	Temperatures map[string]float32            `json:"t"`
	LoadAvg      [3]float64                    `json:"la"`
	Battery      [2]uint8                      `json:"bat"`
	Batteries    map[string]uint8              `json:"bats"`
	ExtraFs      map[string]SystemAlertFsStats `json:"efs"`
	ZfsPools     map[string]SystemAlertZfsPool `json:"z"`
}

type SystemAlertGPUData struct {
	Usage float64 `json:"u"`
}

type SystemAlertZfsPool struct {
	Raw   bool    `json:"raw,omitzero"`
	Total float64 `json:"d"`
	Used  float64 `json:"du"`
}

type SystemAlertData struct {
	systemRecord *core.Record
	alertData    CachedAlertData
	name         string
	unit         string
	val          float64
	threshold    float64
	triggered    bool
	time         time.Time
	count        uint8
	min          uint8
	mapSums      map[string]float32
	descriptor   string // override descriptor in notification body (for temp sensor, disk partition, etc)
}

// notification services that support title param
var supportsTitle = map[string]struct{}{
	"bark":       {},
	"discord":    {},
	"gotify":     {},
	"ifttt":      {},
	"join":       {},
	"lark":       {},
	"ntfy":       {},
	"opsgenie":   {},
	"pushbullet": {},
	"pushover":   {},
	"slack":      {},
	"teams":      {},
	"telegram":   {},
	"zulip":      {},
}

// quietHoursLocations caches loaded time zones for daily quiet hours windows
var quietHoursLocations sync.Map

// loadQuietHoursLocation returns the time zone for a quiet hours record, defaulting to UTC
func loadQuietHoursLocation(tz string) (*time.Location, error) {
	if tz == "" {
		return time.UTC, nil
	}
	if tz == "Local" {
		return nil, fmt.Errorf("invalid timezone %q", tz)
	}
	if cached, ok := quietHoursLocations.Load(tz); ok {
		return cached.(*time.Location), nil
	}
	loc, err := time.LoadLocation(tz)
	if err != nil {
		return nil, err
	}
	quietHoursLocations.Store(tz, loc)
	return loc, nil
}

// NewAlertManager creates a new AlertManager instance.
func NewAlertManager(app hubLike) *AlertManager {
	am := &AlertManager{
		hub:             app,
		alertsCache:     NewAlertsCache(app),
		networkMonitors: newNetworkMonitorCache(app),
	}
	am.bindEvents()
	return am
}

// Bind events to the alerts collection lifecycle
func (am *AlertManager) bindEvents() {
	am.bindNetworkMonitorAlertEvents()
	am.hub.OnRecordAfterUpdateSuccess("alerts").BindFunc(updateHistoryOnAlertUpdate)
	am.hub.OnRecordAfterDeleteSuccess("alerts").BindFunc(resolveHistoryOnAlertDelete)
	am.hub.OnRecordAfterUpdateSuccess("smart_devices").BindFunc(am.handleSmartDeviceAlert)
	am.hub.OnRecordAfterCreateSuccess("zfs_pools").BindFunc(am.handleZfsPoolCreateAlert)
	am.hub.OnRecordAfterUpdateSuccess("zfs_pools").BindFunc(am.handleZfsPoolAlert)
	am.hub.OnRecordAfterDeleteSuccess("zfs_pools").BindFunc(resolveZfsPoolHistoryOnDelete)
	am.hub.OnRecordValidate("quiet_hours").BindFunc(func(e *core.RecordEvent) error {
		tz := e.Record.GetString("timezone")
		if tz == "" {
			return e.Next()
		}
		if _, err := loadQuietHoursLocation(tz); err != nil {
			return validation.Errors{"timezone": validation.NewError("validation_invalid_timezone", "Invalid timezone.")}
		}
		return e.Next()
	})

	am.hub.OnServe().BindFunc(func(e *core.ServeEvent) error {
		// Populate all alerts into cache on startup
		_ = am.alertsCache.PopulateFromDB(true)

		if err := resolveStatusAlerts(e.App); err != nil {
			e.App.Logger().Error("Failed to resolve stale status alerts", "err", err)
		}
		if err := resolveSystemdAlerts(e.App); err != nil {
			e.App.Logger().Error("Failed to resolve stale systemd alerts", "err", err)
		}
		if err := am.restorePendingStatusAlerts(); err != nil {
			e.App.Logger().Error("Failed to restore pending status alerts", "err", err)
		}
		return e.Next()
	})
}

// isDailyQuietHoursActive reports whether now falls within the daily window, evaluated in loc
func isDailyQuietHoursActive(start, end, now time.Time, loc *time.Location) bool {
	startHour, startMin, _ := start.In(loc).Clock()
	endHour, endMin, _ := end.In(loc).Clock()
	nowHour, nowMin, _ := now.In(loc).Clock()

	// Convert to minutes since midnight for easier comparison
	startMinutes := startHour*60 + startMin
	endMinutes := endHour*60 + endMin
	nowMinutes := nowHour*60 + nowMin

	if endMinutes < startMinutes {
		// Window crosses midnight (e.g., 23:00 - 01:00)
		return nowMinutes >= startMinutes || nowMinutes < endMinutes
	}
	// Normal case (e.g., 09:00 - 17:00)
	return nowMinutes >= startMinutes && nowMinutes < endMinutes
}

// IsNotificationSilenced checks if a notification should be silenced based on configured quiet hours
func (am *AlertManager) IsNotificationSilenced(userID, systemID string) bool {
	// Query for quiet hours windows that match this user and system
	// Include both global windows (system is null/empty) and system-specific windows
	var filter string
	var params dbx.Params

	if systemID == "" {
		// If no systemID provided, only check global windows
		filter = "user={:user} AND system=''"
		params = dbx.Params{"user": userID}
	} else {
		// Check both global and system-specific windows
		filter = "user={:user} AND (system='' OR system={:system})"
		params = dbx.Params{
			"user":   userID,
			"system": systemID,
		}
	}

	quietHourWindows, err := am.hub.FindAllRecords("quiet_hours", dbx.NewExp(filter, params))
	if err != nil || len(quietHourWindows) == 0 {
		return false
	}

	now := time.Now().UTC()

	for _, window := range quietHourWindows {
		windowType := window.GetString("type")
		start := window.GetDateTime("start").Time()
		end := window.GetDateTime("end").Time()

		if windowType == "daily" {
			// Daily windows store a timezone so they stay correct across DST changes
			loc, err := loadQuietHoursLocation(window.GetString("timezone"))
			if err != nil {
				am.hub.Logger().Warn("Invalid quiet hours timezone, falling back to UTC", "timezone", window.GetString("timezone"), "err", err)
				loc = time.UTC
			}
			if isDailyQuietHoursActive(start, end, now, loc) {
				return true
			}
		} else {
			// One-time window: check if current time is within the date range
			if (now.After(start) || now.Equal(start)) && now.Before(end) {
				return true
			}
		}
	}

	return false
}

// SendAlert sends an alert to the user
func (am *AlertManager) SendAlert(data AlertMessageData) error {
	// Stored subscriptions and queued notifications may outlive system access.
	if data.SystemID != "" && !userHasSystem(am.hub, data.UserID, data.SystemID) {
		return nil
	}
	// Check if alert is silenced
	if am.IsNotificationSilenced(data.UserID, data.SystemID) {
		am.hub.Logger().Info("Notification silenced", "user", data.UserID, "system", data.SystemID, "title", data.Title)
		return nil
	}

	// get user settings
	record, err := am.hub.FindFirstRecordByFilter(
		"user_settings", "user={:user}",
		dbx.Params{"user": data.UserID},
	)
	if err != nil {
		return err
	}
	// unmarshal user settings
	userAlertSettings := UserNotificationSettings{
		Emails:   []string{},
		Webhooks: []string{},
	}
	if err := record.UnmarshalJSONField("settings", &userAlertSettings); err != nil {
		am.hub.Logger().Error("Failed to unmarshal user settings", "err", err)
	}
	// send alerts via webhooks
	send := sendPublicNotification
	if len(userAlertSettings.Webhooks) > 0 {
		// Read the owner's current role at delivery time, including for URLs
		// saved before an admin was demoted. Never fall back on lookup failure.
		owner, err := am.hub.FindRecordById("users", data.UserID)
		if err != nil {
			return fmt.Errorf("load notification owner: %w", err)
		}
		if owner.GetString("role") == "admin" {
			send = shoutrrr.Send
		}
	}
	for _, webhook := range userAlertSettings.Webhooks {
		if err := am.sendShoutrrrAlert(webhook, data.Title, data.Message, data.Link, data.LinkText, send); err != nil {
			am.hub.Logger().Error("Failed to send shoutrrr alert", "err", err)
		}
	}
	// send alerts via email
	if len(userAlertSettings.Emails) == 0 {
		return nil
	}
	addresses := []mail.Address{}
	for _, address := range userAlertSettings.Emails {
		addresses = append(addresses, mail.Address{Address: address})
	}
	message := mailer.Message{
		To:      addresses,
		Subject: data.Title,
		Text:    data.Message + fmt.Sprintf("\n\n%s", data.Link),
		From: mail.Address{
			Address: am.hub.Settings().Meta.SenderAddress,
			Name:    am.hub.Settings().Meta.SenderName,
		},
	}
	if html, err := email.RenderAlert(email.Alert{
		Title:        data.Title,
		Message:      data.Message,
		Link:         data.Link,
		LinkText:     data.LinkText,
		SettingsLink: am.hub.MakeLink("settings", "notifications"),
	}); err != nil {
		am.hub.Logger().Error("Failed to render email alert HTML", "err", err)
	} else {
		message.HTML = html
	}
	err = am.hub.NewMailClient().Send(&message)
	if err != nil {
		return err
	}
	am.hub.Logger().Info("Sent email alert", "to", message.To, "subj", message.Subject)
	return nil
}

// SendShoutrrrAlert sends an alert via a Shoutrrr URL
func (am *AlertManager) SendShoutrrrAlert(notificationUrl, title, message, link, linkText string) error {
	return am.sendShoutrrrAlert(notificationUrl, title, message, link, linkText, shoutrrr.Send)
}

func (am *AlertManager) sendShoutrrrAlert(notificationUrl, title, message, link, linkText string, send func(string, string) error) error {
	// Parse the URL
	parsedURL, err := url.Parse(notificationUrl)
	if err != nil {
		return fmt.Errorf("error parsing URL: %v", err)
	}
	scheme := parsedURL.Scheme
	queryParams := parsedURL.Query()

	// Add title
	if _, ok := supportsTitle[scheme]; ok {
		queryParams.Add("title", title)
	} else if scheme == "mattermost" {
		// use markdown title for mattermost
		message = "##### " + title + "\n\n" + message
	} else if scheme == "generic" && queryParams.Has("template") {
		// add title as property if using generic with template json
		titleKey := queryParams.Get("titlekey")
		if titleKey == "" {
			titleKey = "title"
		}
		queryParams.Add("$"+titleKey, title)
	} else {
		// otherwise just add title to message
		message = title + "\n\n" + message
	}

	// Add link
	switch scheme {
	case "ntfy":
		queryParams.Add("Actions", fmt.Sprintf("view, %s, %s", linkText, link))
	case "lark":
		queryParams.Add("link", link)
	case "bark":
		queryParams.Add("url", link)
	default:
		message += "\n\n" + link
	}

	// Encode the modified query parameters back into the URL
	parsedURL.RawQuery = queryParams.Encode()
	// log.Println("URL after modification:", parsedURL.String())

	err = send(parsedURL.String(), message)

	if err == nil {
		am.hub.Logger().Info("Sent shoutrrr alert", "title", title)
	} else {
		am.hub.Logger().Error("Error sending shoutrrr alert", "err", err)
		return err
	}
	return nil
}

// setAlertTriggered updates the "triggered" status of an alert record in the database
func (am *AlertManager) setAlertTriggered(alert CachedAlertData, triggered bool) error {
	alertRecord, err := am.hub.FindRecordById("alerts", alert.Id)
	if err != nil {
		return err
	}
	alertRecord.Set("triggered", triggered)
	return am.hub.Save(alertRecord)
}
