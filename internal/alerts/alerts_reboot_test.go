//go:build testing

package alerts_test

import (
	"testing"
	"time"

	"ganigeorgiev.com/pocketbase/dbx"
	"ganigeorgiev.com/pocketbase/pocketbase/core"
	beszelTests "github.com/henrygd/beszel/internal/tests"
	"github.com/stretchr/testify/assert"
	"github.com/stretchr/testify/require"
)

// rebootTestSetup creates a system shared by two users who both have email and a Reboot alert.
func rebootTestSetup(t *testing.T) (*beszelTests.TestHub, *core.Record, [2]*core.Record) {
	t.Helper()
	hub, user := beszelTests.GetHubWithUser(t)
	t.Cleanup(hub.Cleanup)
	other, err := beszelTests.CreateUser(hub, "other@example.com", "password")
	require.NoError(t, err)

	// "paused" avoids spawning a background updater goroutine
	systems, err := beszelTests.CreateSystems(hub, 1, user.Id, "paused")
	require.NoError(t, err)
	system := systems[0]
	system.Set("users", []string{user.Id, other.Id})
	require.NoError(t, hub.Save(system))

	users := [2]*core.Record{user, other}
	for _, u := range users {
		settings, err := hub.FindFirstRecordByFilter("user_settings", "user={:user}", dbx.Params{"user": u.Id})
		if err != nil {
			collection, err := hub.FindCollectionByNameOrId("user_settings")
			require.NoError(t, err)
			settings = core.NewRecord(collection)
			settings.Set("user", u.Id)
		}
		settings.Set("settings", `{"emails":["test@example.com"],"webhooks":[]}`)
		require.NoError(t, hub.Save(settings))
		_, err = beszelTests.CreateRecord(hub, "alerts", map[string]any{
			"name": "Reboot", "system": system.Id, "user": u.Id,
		})
		require.NoError(t, err)
	}
	return hub, system, users
}

func rebootHistory(t *testing.T, hub *beszelTests.TestHub, userID string) []*core.Record {
	t.Helper()
	records, err := hub.FindAllRecords("alerts_history", dbx.HashExp{"name": "Reboot", "user": userID})
	require.NoError(t, err)
	return records
}

func TestRebootAlertNotifiesEachUser(t *testing.T) {
	hub, system, users := rebootTestSetup(t)
	before := hub.TestMailer.TotalSend()

	require.NoError(t, hub.HandleRebootAlert(system))

	assert.Equal(t, before+2, hub.TestMailer.TotalSend())
	assert.Contains(t, hub.TestMailer.LastMessage().Subject, "System rebooted: "+system.GetString("name"))
	for _, user := range users {
		history := rebootHistory(t, hub, user.Id)
		require.Len(t, history, 1)
		assert.Equal(t, system.Id, history[0].GetString("system"))
		assert.False(t, history[0].GetDateTime("resolved").IsZero(), "reboot history should already be resolved")
	}
}

func TestRebootAlertQuietHours(t *testing.T) {
	hub, system, users := rebootTestSetup(t)
	now := time.Now().UTC()
	_, err := beszelTests.CreateRecord(hub, "quiet_hours", map[string]any{
		"user": users[0].Id, "system": system.Id, "type": "one-time",
		"start": now.Add(-time.Hour), "end": now.Add(time.Hour),
	})
	require.NoError(t, err)
	before := hub.TestMailer.TotalSend()

	require.NoError(t, hub.HandleRebootAlert(system))

	assert.Equal(t, before+1, hub.TestMailer.TotalSend(), "only the user without quiet hours is notified")
	assert.Len(t, rebootHistory(t, hub, users[0].Id), 1, "silenced reboots are still recorded")
}

func TestRebootAlertSkipsUserWithoutAccess(t *testing.T) {
	hub, system, users := rebootTestSetup(t)
	// Raw SQL keeps the subscription in place, as hooks may clean it up.
	_, err := hub.DB().NewQuery("UPDATE systems SET users = json_array({:user}) WHERE id = {:id}").
		Bind(dbx.Params{"user": users[0].Id, "id": system.Id}).Execute()
	require.NoError(t, err)
	before := hub.TestMailer.TotalSend()

	require.NoError(t, hub.HandleRebootAlert(system))

	assert.Equal(t, before+1, hub.TestMailer.TotalSend())
	assert.Len(t, rebootHistory(t, hub, users[0].Id), 1)
	assert.Empty(t, rebootHistory(t, hub, users[1].Id))
}
