//go:build testing

package alerts

import (
	"testing"

	"ganigeorgiev.com/pocketbase/pocketbase/core"
	pbtests "ganigeorgiev.com/pocketbase/pocketbase/tests"
	_ "github.com/henrygd/beszel/internal/migrations"
	"github.com/stretchr/testify/assert"
	"github.com/stretchr/testify/require"
)

// panickingLinkHub panics while an alert is being built for sending, standing in
// for any bug in evaluating an alert.
type panickingLinkHub struct{ core.App }

func (panickingLinkHub) MakeLink(...string) string { panic("injected panic in alert hook") }

func saveRecord(t *testing.T, app core.App, collection string, fields map[string]any) *core.Record {
	t.Helper()
	col, err := app.FindCachedCollectionByNameOrId(collection)
	require.NoError(t, err)
	record := core.NewRecord(col)
	record.Load(fields)
	require.NoError(t, app.SaveNoValidate(record))
	// Reload so Original() holds the saved values that update hooks compare against.
	record, err = app.FindRecordById(collection, record.Id)
	require.NoError(t, err)
	return record
}

// These hooks fire in the after-commit callbacks of the system updater's and the
// SMART/ZFS fetches' transactions. A panic must not escape the save that fired
// it, or the updater would mark a reachable system down.
func TestAlertHookPanicDoesNotEscapeSave(t *testing.T) {
	app, err := pbtests.NewTestApp(t.TempDir())
	require.NoError(t, err)
	t.Cleanup(app.Cleanup)
	am := NewTestAlertManagerWithoutWorker(panickingLinkHub{app})
	am.bindEvents()

	usersCol, err := app.FindCachedCollectionByNameOrId("users")
	require.NoError(t, err)
	user := core.NewRecord(usersCol)
	user.SetEmail("user@example.com")
	user.SetPassword("password123456")
	require.NoError(t, app.Save(user))
	system := saveRecord(t, app, "systems", map[string]any{"name": "host", "host": "127.0.0.1", "users": []string{user.Id}})

	t.Run("zfs pool created degraded", func(t *testing.T) {
		logs := captureSlog(t)
		col, err := app.FindCachedCollectionByNameOrId("zfs_pools")
		require.NoError(t, err)
		pool := core.NewRecord(col)
		pool.Load(map[string]any{"system": system.Id, "name": "tank", "health": "DEGRADED"})
		require.NotPanics(t, func() { assert.NoError(t, app.SaveNoValidate(pool)) })
		assert.Contains(t, logs.String(), `task="zfs pool alert"`, "the hook should have panicked")
	})

	t.Run("zfs pool degrades", func(t *testing.T) {
		pool := saveRecord(t, app, "zfs_pools", map[string]any{"system": system.Id, "name": "backup", "health": "ONLINE"})
		pool.Set("health", "DEGRADED")
		logs := captureSlog(t)
		require.NotPanics(t, func() { assert.NoError(t, app.SaveNoValidate(pool)) })
		assert.Contains(t, logs.String(), `task="zfs pool alert"`, "the hook should have panicked")
	})

	t.Run("smart device fails", func(t *testing.T) {
		device := saveRecord(t, app, "smart_devices", map[string]any{"system": system.Id, "name": "/dev/sda", "state": "PASSED"})
		device.Set("state", "FAILED")
		logs := captureSlog(t)
		require.NotPanics(t, func() { assert.NoError(t, app.SaveNoValidate(device)) })
		assert.Contains(t, logs.String(), `task="smart device alert"`, "the hook should have panicked")
	})
}
