//go:build testing

package alerts_test

import (
	"testing"
	"testing/synctest"
	"time"

	"github.com/henrygd/beszel/internal/alerts"
	beszelTests "github.com/henrygd/beszel/internal/tests"

	"ganigeorgiev.com/pocketbase/dbx"
	validation "ganigeorgiev.com/pocketbase/ozzo-validation/v4"
	"ganigeorgiev.com/pocketbase/pocketbase/core"
	"github.com/stretchr/testify/assert"
	"github.com/stretchr/testify/require"
)

func TestAlertSilencedOneTime(t *testing.T) {
	hub, user := beszelTests.GetHubWithUser(t)
	defer hub.Cleanup()

	// Create a system
	systems, err := beszelTests.CreateSystems(hub, 1, user.Id, "up")
	assert.NoError(t, err)
	system := systems[0]

	// Create an alert
	alert, err := beszelTests.CreateRecord(hub, "alerts", map[string]any{
		"name":   "CPU",
		"system": system.Id,
		"user":   user.Id,
		"value":  80,
		"min":    1,
	})
	assert.NoError(t, err)

	// Create a one-time quiet hours window (current time - 1 hour to current time + 1 hour)
	now := time.Now().UTC()
	startTime := now.Add(-1 * time.Hour)
	endTime := now.Add(1 * time.Hour)

	_, err = beszelTests.CreateRecord(hub, "quiet_hours", map[string]any{
		"user":   user.Id,
		"system": system.Id,
		"type":   "one-time",
		"start":  startTime,
		"end":    endTime,
	})
	assert.NoError(t, err)

	// Get alert manager
	am := alerts.NewAlertManager(hub)
	defer am.Stop()

	// Test that alert is silenced
	silenced := am.IsNotificationSilenced(user.Id, system.Id)
	assert.True(t, silenced, "Alert should be silenced during active one-time window")

	// Create a window that has already ended
	pastStart := now.Add(-3 * time.Hour)
	pastEnd := now.Add(-2 * time.Hour)

	_, err = beszelTests.CreateRecord(hub, "quiet_hours", map[string]any{
		"user":   user.Id,
		"system": system.Id,
		"type":   "one-time",
		"start":  pastStart,
		"end":    pastEnd,
	})
	assert.NoError(t, err)

	// Should still be silenced because of the first window
	silenced = am.IsNotificationSilenced(user.Id, system.Id)
	assert.True(t, silenced, "Alert should still be silenced (past window doesn't affect active window)")

	// Clear all windows and create a future window
	_, err = hub.DB().NewQuery("DELETE FROM quiet_hours").Execute()
	assert.NoError(t, err)

	futureStart := now.Add(2 * time.Hour)
	futureEnd := now.Add(3 * time.Hour)

	_, err = beszelTests.CreateRecord(hub, "quiet_hours", map[string]any{
		"user":   user.Id,
		"system": system.Id,
		"type":   "one-time",
		"start":  futureStart,
		"end":    futureEnd,
	})
	assert.NoError(t, err)

	// Alert should NOT be silenced (window hasn't started yet)
	silenced = am.IsNotificationSilenced(user.Id, system.Id)
	assert.False(t, silenced, "Alert should not be silenced (window hasn't started)")

	_ = alert
}

func TestAlertSilencedDaily(t *testing.T) {
	hub, user := beszelTests.GetHubWithUser(t)
	defer hub.Cleanup()

	// Create a system
	systems, err := beszelTests.CreateSystems(hub, 1, user.Id, "up")
	assert.NoError(t, err)
	system := systems[0]

	// Get alert manager
	am := alerts.NewAlertManager(hub)
	defer am.Stop()

	// Get current hour and create a window that includes current time
	now := time.Now().UTC()
	currentHour := now.Hour()
	currentMin := now.Minute()

	// Create a window from 1 hour ago to 1 hour from now
	startHour := (currentHour - 1 + 24) % 24
	endHour := (currentHour + 1) % 24

	// Create times with just the hours/minutes we want (date doesn't matter for daily)
	startTime := time.Date(2000, 1, 1, startHour, currentMin, 0, 0, time.UTC)
	endTime := time.Date(2000, 1, 1, endHour, currentMin, 0, 0, time.UTC)

	_, err = beszelTests.CreateRecord(hub, "quiet_hours", map[string]any{
		"user":   user.Id,
		"system": system.Id,
		"type":   "daily",
		"start":  startTime,
		"end":    endTime,
	})
	assert.NoError(t, err)

	// Alert should be silenced (current time is within the daily window)
	silenced := am.IsNotificationSilenced(user.Id, system.Id)
	assert.True(t, silenced, "Alert should be silenced during active daily window")

	// Clear windows and create one that doesn't include current time
	_, err = hub.DB().NewQuery("DELETE FROM quiet_hours").Execute()
	assert.NoError(t, err)

	// Create a window from 6-12 hours from now
	futureStartHour := (currentHour + 6) % 24
	futureEndHour := (currentHour + 12) % 24

	startTime = time.Date(2000, 1, 1, futureStartHour, 0, 0, 0, time.UTC)
	endTime = time.Date(2000, 1, 1, futureEndHour, 0, 0, 0, time.UTC)

	_, err = beszelTests.CreateRecord(hub, "quiet_hours", map[string]any{
		"user":   user.Id,
		"system": system.Id,
		"type":   "daily",
		"start":  startTime,
		"end":    endTime,
	})
	assert.NoError(t, err)

	// Alert should NOT be silenced
	silenced = am.IsNotificationSilenced(user.Id, system.Id)
	assert.False(t, silenced, "Alert should not be silenced (outside daily window)")
}

func TestAlertSilencedDailyMidnightCrossing(t *testing.T) {
	hub, user := beszelTests.GetHubWithUser(t)
	defer hub.Cleanup()

	// Create a system
	systems, err := beszelTests.CreateSystems(hub, 1, user.Id, "up")
	assert.NoError(t, err)
	system := systems[0]

	// Get alert manager
	am := alerts.NewAlertManager(hub)
	defer am.Stop()

	// Create a window that crosses midnight: 22:00 - 02:00
	startTime := time.Date(2000, 1, 1, 22, 0, 0, 0, time.UTC)
	endTime := time.Date(2000, 1, 1, 2, 0, 0, 0, time.UTC)

	_, err = beszelTests.CreateRecord(hub, "quiet_hours", map[string]any{
		"user":   user.Id,
		"system": system.Id,
		"type":   "daily",
		"start":  startTime,
		"end":    endTime,
	})
	assert.NoError(t, err)

	// Test with a time at 23:00 (should be silenced)
	// We can't control the actual current time, but we can verify the logic
	// by checking if the window was created correctly
	windows, err := hub.FindAllRecords("quiet_hours", dbx.HashExp{
		"user":   user.Id,
		"system": system.Id,
	})
	assert.NoError(t, err)
	assert.Len(t, windows, 1, "Should have created 1 window")

	window := windows[0]
	assert.Equal(t, "daily", window.GetString("type"))
	assert.Equal(t, 22, window.GetDateTime("start").Time().Hour())
	assert.Equal(t, 2, window.GetDateTime("end").Time().Hour())
}

func TestAlertSilencedGlobal(t *testing.T) {
	hub, user := beszelTests.GetHubWithUser(t)
	defer hub.Cleanup()

	// Create multiple systems
	systems, err := beszelTests.CreateSystems(hub, 3, user.Id, "up")
	assert.NoError(t, err)

	// Get alert manager
	am := alerts.NewAlertManager(hub)
	defer am.Stop()

	// Create a global quiet hours window (no system specified)
	now := time.Now().UTC()
	startTime := now.Add(-1 * time.Hour)
	endTime := now.Add(1 * time.Hour)

	_, err = beszelTests.CreateRecord(hub, "quiet_hours", map[string]any{
		"user":  user.Id,
		"type":  "one-time",
		"start": startTime,
		"end":   endTime,
		// system field is empty/null for global windows
	})
	assert.NoError(t, err)

	// All systems should be silenced
	for _, system := range systems {
		silenced := am.IsNotificationSilenced(user.Id, system.Id)
		assert.True(t, silenced, "Alert should be silenced for system %s (global window)", system.Id)
	}

	// Even with a systemID that doesn't exist, should be silenced
	silenced := am.IsNotificationSilenced(user.Id, "nonexistent-system")
	assert.True(t, silenced, "Alert should be silenced for any system (global window)")
}

func TestAlertSilencedSystemSpecific(t *testing.T) {
	hub, user := beszelTests.GetHubWithUser(t)
	defer hub.Cleanup()

	// Create multiple systems
	systems, err := beszelTests.CreateSystems(hub, 2, user.Id, "up")
	assert.NoError(t, err)
	system1 := systems[0]
	system2 := systems[1]

	// Get alert manager
	am := alerts.NewAlertManager(hub)
	defer am.Stop()

	// Create a system-specific quiet hours window for system1 only
	now := time.Now().UTC()
	startTime := now.Add(-1 * time.Hour)
	endTime := now.Add(1 * time.Hour)

	_, err = beszelTests.CreateRecord(hub, "quiet_hours", map[string]any{
		"user":   user.Id,
		"system": system1.Id,
		"type":   "one-time",
		"start":  startTime,
		"end":    endTime,
	})
	assert.NoError(t, err)

	// System1 should be silenced
	silenced := am.IsNotificationSilenced(user.Id, system1.Id)
	assert.True(t, silenced, "Alert should be silenced for system1")

	// System2 should NOT be silenced
	silenced = am.IsNotificationSilenced(user.Id, system2.Id)
	assert.False(t, silenced, "Alert should not be silenced for system2")
}

func TestAlertSilencedMultiUser(t *testing.T) {
	hub, _ := beszelTests.GetHubWithUser(t)
	defer hub.Cleanup()

	// Create two users
	user1, err := beszelTests.CreateUser(hub, "user1@example.com", "password")
	assert.NoError(t, err)

	user2, err := beszelTests.CreateUser(hub, "user2@example.com", "password")
	assert.NoError(t, err)

	// Create a system accessible to both users
	system, err := beszelTests.CreateRecord(hub, "systems", map[string]any{
		"name":  "shared-system",
		"users": []string{user1.Id, user2.Id},
		"host":  "127.0.0.1",
	})
	assert.NoError(t, err)

	// Get alert manager
	am := alerts.NewAlertManager(hub)
	defer am.Stop()

	// Create a quiet hours window for user1 only
	now := time.Now().UTC()
	startTime := now.Add(-1 * time.Hour)
	endTime := now.Add(1 * time.Hour)

	_, err = beszelTests.CreateRecord(hub, "quiet_hours", map[string]any{
		"user":   user1.Id,
		"system": system.Id,
		"type":   "one-time",
		"start":  startTime,
		"end":    endTime,
	})
	assert.NoError(t, err)

	// User1 should be silenced
	silenced := am.IsNotificationSilenced(user1.Id, system.Id)
	assert.True(t, silenced, "Alert should be silenced for user1")

	// User2 should NOT be silenced
	silenced = am.IsNotificationSilenced(user2.Id, system.Id)
	assert.False(t, silenced, "Alert should not be silenced for user2")
}

func TestAlertSilencedWithActualAlert(t *testing.T) {
	hub, user := beszelTests.GetHubWithUser(t)
	defer hub.Cleanup()

	synctest.Test(t, func(t *testing.T) {
		t.Cleanup(func() {
			synctest.Wait()
			hub.GetAlertManager().Stop()
		})
		hub.GetSystemManager().ResetContextForTesting(t)

		// Create a system
		systems, err := beszelTests.CreateSystems(hub, 1, user.Id, "up")
		assert.NoError(t, err)
		system := systems[0]

		// Create a status alert
		_, err = beszelTests.CreateRecord(hub, "alerts", map[string]any{
			"name":   "Status",
			"system": system.Id,
			"user":   user.Id,
			"min":    1,
		})
		assert.NoError(t, err)

		// Create user settings with email
		userSettings, err := hub.FindFirstRecordByFilter("user_settings", "user={:user}", dbx.Params{"user": user.Id})
		if err != nil || userSettings == nil {
			userSettings, err = beszelTests.CreateRecord(hub, "user_settings", map[string]any{
				"user": user.Id,
				"settings": map[string]any{
					"emails": []string{"test@example.com"},
				},
			})
			assert.NoError(t, err)
		}

		// Create a quiet hours window
		now := time.Now().UTC()
		startTime := now.Add(-1 * time.Hour)
		endTime := now.Add(1 * time.Hour)

		_, err = beszelTests.CreateRecord(hub, "quiet_hours", map[string]any{
			"user":   user.Id,
			"system": system.Id,
			"type":   "one-time",
			"start":  startTime,
			"end":    endTime,
		})
		assert.NoError(t, err)

		// Get initial email count
		initialEmailCount := hub.TestMailer.TotalSend()

		// Trigger an alert by setting system to down
		system.Set("status", "down")
		err = hub.SaveNoValidate(system)
		assert.NoError(t, err)

		// Wait for the alert to be processed (1 minute + buffer)
		time.Sleep(time.Second * 75)
		synctest.Wait()

		// Check that no email was sent (because alert is silenced)
		finalEmailCount := hub.TestMailer.TotalSend()
		assert.Equal(t, initialEmailCount, finalEmailCount, "No emails should be sent when alert is silenced")

		// Clear quiet hours windows
		_, err = hub.DB().NewQuery("DELETE FROM quiet_hours").Execute()
		assert.NoError(t, err)

		// Reset system to up, then down again
		system.Set("status", "up")
		err = hub.SaveNoValidate(system)
		assert.NoError(t, err)
		time.Sleep(100 * time.Millisecond)

		system.Set("status", "down")
		err = hub.SaveNoValidate(system)
		assert.NoError(t, err)

		// Wait for the alert to be processed
		time.Sleep(time.Second * 75)
		synctest.Wait()

		// Now an email should be sent
		newEmailCount := hub.TestMailer.TotalSend()
		assert.Greater(t, newEmailCount, finalEmailCount, "Email should be sent when not silenced")
	})
}

func TestAlertSilencedNoWindows(t *testing.T) {
	hub, user := beszelTests.GetHubWithUser(t)
	defer hub.Cleanup()

	// Create a system
	systems, err := beszelTests.CreateSystems(hub, 1, user.Id, "up")
	assert.NoError(t, err)
	system := systems[0]

	// Get alert manager
	am := alerts.NewAlertManager(hub)
	defer am.Stop()

	// Without any quiet hours windows, alert should NOT be silenced
	silenced := am.IsNotificationSilenced(user.Id, system.Id)
	assert.False(t, silenced, "Alert should not be silenced when no windows exist")
}

func emailsForQuietHoursAt(t *testing.T, saveZone, storedTZ, savedOn, start, end, downAt string) (sent int) {
	t.Helper()
	hub, user := beszelTests.GetHubWithUser(t)
	defer hub.Cleanup()
	synctest.Test(t, func(t *testing.T) {
		t.Cleanup(func() {
			synctest.Wait()
			hub.GetAlertManager().Stop()
		})
		hub.GetSystemManager().ResetContextForTesting(t)

		loc, err := time.LoadLocation(saveZone)
		require.NoError(t, err)
		at := func(text string) time.Time {
			moment, err := time.ParseInLocation("2006-01-02 15:04", text, loc)
			require.NoError(t, err)
			return moment
		}

		time.Sleep(time.Until(at(savedOn + " 12:00")))
		settings, err := hub.FindFirstRecordByFilter("user_settings", "user={:user}", dbx.Params{"user": user.Id})
		if err != nil || settings == nil {
			_, err = beszelTests.CreateRecord(hub, "user_settings", map[string]any{
				"user":     user.Id,
				"settings": map[string]any{"emails": []string{"test@example.com"}},
			})
			require.NoError(t, err)
		}
		fields := map[string]any{
			"user":  user.Id,
			"type":  "daily",
			"start": at(savedOn + " " + start).UTC(),
			"end":   at(savedOn + " " + end).UTC(),
		}
		if storedTZ != "" {
			fields["timezone"] = storedTZ
		}
		_, err = beszelTests.CreateRecord(hub, "quiet_hours", fields)
		require.NoError(t, err)

		time.Sleep(time.Until(at(downAt)))
		systems, err := beszelTests.CreateSystems(hub, 1, user.Id, "up")
		require.NoError(t, err)
		system := systems[0]
		_, err = beszelTests.CreateRecord(hub, "alerts", map[string]any{
			"name":   "Status",
			"system": system.Id,
			"user":   user.Id,
			"min":    1,
		})
		require.NoError(t, err)

		before := hub.TestMailer.TotalSend()
		system.Set("status", "down")
		require.NoError(t, hub.SaveNoValidate(system))
		time.Sleep(75 * time.Second)
		synctest.Wait()
		sent = hub.TestMailer.TotalSend() - before
	})
	return sent
}

func TestDailyQuietHoursAfterClockChange(t *testing.T) {
	scenarios := []struct {
		name     string
		saveZone string
		storedTZ string
		savedOn  string
		start    string
		end      string
		downAt   string
		want     int
	}{
		{"New York, winter saved, before spring-forward, 22:30", "America/New_York", "America/New_York", "2027-03-01", "22:00", "07:00", "2027-03-10 22:30", 0},
		{"New York, winter saved, before spring-forward, 07:30", "America/New_York", "America/New_York", "2027-03-01", "22:00", "07:00", "2027-03-10 07:30", 1},
		{"New York, winter saved, after spring-forward, 22:30", "America/New_York", "America/New_York", "2027-03-01", "22:00", "07:00", "2027-03-15 22:30", 0},
		{"New York, winter saved, after spring-forward, 07:30", "America/New_York", "America/New_York", "2027-03-01", "22:00", "07:00", "2027-03-15 07:30", 1},
		{"New York, spring-forward skipped interval, 03:00 EDT", "America/New_York", "America/New_York", "2027-01-15", "02:15", "02:45", "2027-03-14 03:00", 1},
		{"New York, spring-forward spanning interval, 03:00 EDT", "America/New_York", "America/New_York", "2027-01-15", "02:30", "04:00", "2027-03-14 03:00", 0},
		{"New York, midnight start 00:00-00:30, 00:00", "America/New_York", "America/New_York", "2027-01-15", "00:00", "00:30", "2027-03-20 00:00", 0},
		{"New York, midnight start 00:00-00:30, 00:30", "America/New_York", "America/New_York", "2027-01-15", "00:00", "00:30", "2027-03-20 00:30", 1},
		{"New York, equal start and end, 12:00", "America/New_York", "America/New_York", "2027-03-01", "12:00", "12:00", "2027-03-20 12:00", 1},
		{"New York, summer saved, after fall-back, 21:30", "America/New_York", "America/New_York", "2027-07-01", "22:00", "07:00", "2027-11-10 21:30", 1},
		{"New York, summer saved, after fall-back, 22:30", "America/New_York", "America/New_York", "2027-07-01", "22:00", "07:00", "2027-11-10 22:30", 0},
		{"New York, summer saved, after fall-back, 06:30", "America/New_York", "America/New_York", "2027-07-01", "22:00", "07:00", "2027-11-11 06:30", 0},
		{"New York, summer saved, after fall-back, 07:30", "America/New_York", "America/New_York", "2027-07-01", "22:00", "07:00", "2027-11-11 07:30", 1},
		{"Paris, winter saved, after spring-forward, 22:30", "Europe/Paris", "Europe/Paris", "2027-03-01", "22:00", "07:00", "2027-03-29 22:30", 0},
		{"New York, same-day window, after spring-forward, 09:30", "America/New_York", "America/New_York", "2027-03-01", "09:00", "17:00", "2027-03-15 09:30", 0},
		{"New York, same-day window, after spring-forward, 17:30", "America/New_York", "America/New_York", "2027-03-01", "09:00", "17:00", "2027-03-15 17:30", 1},
		{"Legacy empty timezone evaluates in UTC (silenced)", "UTC", "", "2027-03-01", "22:00", "07:00", "2027-03-15 22:30", 0},
		{"Legacy empty timezone evaluates in UTC (active alert)", "UTC", "", "2027-03-01", "22:00", "07:00", "2027-03-15 07:30", 1},
	}
	for _, s := range scenarios {
		t.Run(s.name, func(t *testing.T) {
			if got := emailsForQuietHoursAt(t, s.saveZone, s.storedTZ, s.savedOn, s.start, s.end, s.downAt); got != s.want {
				t.Errorf("quiet hours %s-%s (%s), server down at %s: %d emails, want %d", s.start, s.end, s.storedTZ, s.downAt, got, s.want)
			}
		})
	}
}

func TestDailyQuietHoursFallBackAndInvalidTimezone(t *testing.T) {
	// Ambiguous fall-back hour 01:15-01:45 in America/New_York on 2027-11-07
	start := time.Date(2027, 7, 15, 5, 15, 0, 0, time.UTC) // 01:15 EDT
	end := time.Date(2027, 7, 15, 5, 45, 0, 0, time.UTC)   // 01:45 EDT
	for _, tc := range []struct {
		name   string
		downAt time.Time
		want   int
	}{
		{"first 01:30 EDT is silenced", time.Date(2027, 11, 7, 5, 30, 0, 0, time.UTC), 0},
		{"second 01:30 EST is silenced", time.Date(2027, 11, 7, 6, 30, 0, 0, time.UTC), 0},
		{"01:45 EST sends alert", time.Date(2027, 11, 7, 6, 45, 0, 0, time.UTC), 1},
	} {
		t.Run(tc.name, func(t *testing.T) {
			hub, user := beszelTests.GetHubWithUser(t)
			defer hub.Cleanup()
			synctest.Test(t, func(t *testing.T) {
				t.Cleanup(func() {
					synctest.Wait()
					hub.GetAlertManager().Stop()
				})
				hub.GetSystemManager().ResetContextForTesting(t)
				settings, err := hub.FindFirstRecordByFilter("user_settings", "user={:user}", dbx.Params{"user": user.Id})
				if err != nil || settings == nil {
					_, err = beszelTests.CreateRecord(hub, "user_settings", map[string]any{
						"user":     user.Id,
						"settings": map[string]any{"emails": []string{"test@example.com"}},
					})
					require.NoError(t, err)
				}
				_, err = beszelTests.CreateRecord(hub, "quiet_hours", map[string]any{
					"user":     user.Id,
					"type":     "daily",
					"start":    start,
					"end":      end,
					"timezone": "America/New_York",
				})
				require.NoError(t, err)

				time.Sleep(time.Until(tc.downAt))
				systems, err := beszelTests.CreateSystems(hub, 1, user.Id, "up")
				require.NoError(t, err)
				_, err = beszelTests.CreateRecord(hub, "alerts", map[string]any{
					"name":   "Status",
					"system": systems[0].Id,
					"user":   user.Id,
					"min":    1,
				})
				require.NoError(t, err)
				before := hub.TestMailer.TotalSend()
				systems[0].Set("status", "down")
				require.NoError(t, hub.SaveNoValidate(systems[0]))
				time.Sleep(75 * time.Second)
				synctest.Wait()
				assert.Equal(t, tc.want, hub.TestMailer.TotalSend()-before)
			})
		})
	}

	// Pre-existing record with an invalid stored timezone falls back to UTC
	t.Run("invalid stored timezone falls back to UTC", func(t *testing.T) {
		hub, user := beszelTests.GetHubWithUser(t)
		defer hub.Cleanup()
		collection, err := hub.FindCachedCollectionByNameOrId("quiet_hours")
		require.NoError(t, err)
		now := time.Now().UTC()
		// Save directly to bypass validation and simulate a malformed legacy record
		window := core.NewRecord(collection)
		window.Load(map[string]any{
			"user":     user.Id,
			"type":     "daily",
			"start":    now.Add(-30 * time.Minute),
			"end":      now.Add(30 * time.Minute),
			"timezone": "Mars/Olympus",
		})
		require.NoError(t, hub.SaveNoValidate(window))
		assert.True(t, hub.GetAlertManager().IsNotificationSilenced(user.Id, ""))
	})
}

func TestQuietHoursTimezoneValidation(t *testing.T) {
	hub, user := beszelTests.GetHubWithUser(t)
	defer hub.Cleanup()

	start := time.Date(2000, 1, 1, 22, 0, 0, 0, time.UTC)
	end := time.Date(2000, 1, 1, 7, 0, 0, 0, time.UTC)

	var created *core.Record
	for _, tz := range []string{"America/New_York", "UTC", ""} {
		rec, err := beszelTests.CreateRecord(hub, "quiet_hours", map[string]any{
			"user":     user.Id,
			"type":     "daily",
			"start":    start,
			"end":      end,
			"timezone": tz,
		})
		require.NoError(t, err, "timezone %q should be valid", tz)
		created = rec
	}

	// One-time record without timezone should remain valid
	_, err := beszelTests.CreateRecord(hub, "quiet_hours", map[string]any{
		"user":  user.Id,
		"type":  "one-time",
		"start": start,
		"end":   end,
	})
	require.NoError(t, err, "one-time window without timezone should be valid")

	for _, tz := range []string{"Mars/Olympus", "Local", "../UTC"} {
		_, err := beszelTests.CreateRecord(hub, "quiet_hours", map[string]any{
			"user":     user.Id,
			"type":     "daily",
			"start":    start,
			"end":      end,
			"timezone": tz,
		})
		var errs validation.Errors
		require.ErrorAs(t, err, &errs, "timezone %q should return validation.Errors", tz)
		tzErr, ok := errs["timezone"].(validation.Error)
		require.True(t, ok, "timezone %q should fail on timezone field", tz)
		assert.Equal(t, "validation_invalid_timezone", tzErr.Code())
	}

	// Updating an existing record to an invalid timezone should fail with the same contract
	created.Set("timezone", "Mars/Olympus")
	err = hub.Save(created)
	var errs validation.Errors
	require.ErrorAs(t, err, &errs)
	tzErr, ok := errs["timezone"].(validation.Error)
	require.True(t, ok)
	assert.Equal(t, "validation_invalid_timezone", tzErr.Code())
}
