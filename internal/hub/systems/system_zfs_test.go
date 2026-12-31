//go:build testing

package systems

import (
	"context"
	"errors"
	"log/slog"
	"testing"
	"time"

	"github.com/blang/semver"
	"github.com/henrygd/beszel/internal/entities/system"
	"github.com/henrygd/beszel/internal/entities/zfs"
	"github.com/henrygd/beszel/internal/hub/expirymap"
	"github.com/henrygd/beszel/internal/hub/ws"
	"github.com/stretchr/testify/assert"
	"github.com/stretchr/testify/require"
)

func TestSupportsZfsData(t *testing.T) {
	sys := &System{}
	sys.setAgentVersion(semver.MustParse("0.18.8"))
	assert.False(t, sys.supportsZfsData())

	sys.setAgentVersion(semver.MustParse("0.18.9"))
	assert.True(t, sys.supportsZfsData())
}

func TestRecordZfsFetchResult(t *testing.T) {
	sm := &SystemManager{zfsFetchMap: expirymap.New[zfsFetchState](time.Hour)}
	t.Cleanup(sm.zfsFetchMap.StopCleaner)

	sys := &System{
		Id:          "system-1",
		manager:     sm,
		zfsInterval: time.Hour,
	}

	// Successful fetch with pools
	sys.recordZfsFetchResult(nil, 2)
	state, ok := sm.zfsFetchMap.GetOk(sys.Id)
	assert.True(t, ok, "expected zfs fetch result to be stored")
	assert.True(t, state.Successful, "expected successful fetch state to be recorded")

	// Failed fetch
	sys.recordZfsFetchResult(errors.New("failed"), 0)
	state, ok = sm.zfsFetchMap.GetOk(sys.Id)
	assert.True(t, ok, "expected failed zfs fetch state to be stored")
	assert.False(t, state.Successful, "expected failed zfs fetch state to be marked unsuccessful")

	// Successful fetch but no pools
	sys.recordZfsFetchResult(nil, 0)
	state, ok = sm.zfsFetchMap.GetOk(sys.Id)
	assert.True(t, ok, "expected fetch with zero pools to be stored")
	assert.False(t, state.Successful, "expected fetch with zero pools to be marked unsuccessful")
}

func TestShouldFetchZfs(t *testing.T) {
	sm := &SystemManager{zfsFetchMap: expirymap.New[zfsFetchState](time.Hour)}
	t.Cleanup(sm.zfsFetchMap.StopCleaner)

	sys := &System{
		Id:          "system-1",
		manager:     sm,
		zfsInterval: time.Hour,
	}

	assert.True(t, sys.shouldFetchZfs(), "expected initial zfs fetch to be allowed")

	sys.recordZfsFetchResult(errors.New("failed"), 0)
	assert.False(t, sys.shouldFetchZfs(), "expected zfs fetch to be blocked while interval entry exists")

	sm.zfsFetchMap.Remove(sys.Id)
	assert.True(t, sys.shouldFetchZfs(), "expected zfs fetch to be allowed after interval entry is cleared")
}

func TestZfsFetchIntervalDefault(t *testing.T) {
	sys := &System{}
	assert.Equal(t, time.Hour, sys.zfsFetchInterval())

	sys.zfsInterval = 5 * time.Minute
	assert.Equal(t, 5*time.Minute, sys.zfsFetchInterval())
}

func TestResetFailedZfsFetchState(t *testing.T) {
	sm := &SystemManager{zfsFetchMap: expirymap.New[zfsFetchState](time.Hour)}
	t.Cleanup(sm.zfsFetchMap.StopCleaner)

	sm.zfsFetchMap.Set("system-1", zfsFetchState{LastAttempt: time.Now().UnixMilli(), Successful: false}, time.Hour)
	sm.resetFailedZfsFetchState("system-1")
	_, ok := sm.zfsFetchMap.GetOk("system-1")
	assert.False(t, ok, "expected failed zfs fetch state to be cleared on reconnect")

	sm.zfsFetchMap.Set("system-1", zfsFetchState{LastAttempt: time.Now().UnixMilli(), Successful: true}, time.Hour)
	sm.resetFailedZfsFetchState("system-1")
	_, ok = sm.zfsFetchMap.GetOk("system-1")
	assert.True(t, ok, "expected successful zfs fetch state to be preserved")
}

type syncSignalHandler struct {
	done chan struct{}
}

func (h syncSignalHandler) Enabled(_ context.Context, level slog.Level) bool {
	return level >= slog.LevelWarn
}

func (h syncSignalHandler) Handle(_ context.Context, r slog.Record) error {
	if r.Message == "failed to sync monitors to agent" {
		select {
		case h.done <- struct{}{}:
		default:
		}
	}
	return nil
}
func (h syncSignalHandler) WithAttrs([]slog.Attr) slog.Handler { return h }
func (h syncSignalHandler) WithGroup(string) slog.Handler      { return h }

type syncSignalHub struct {
	stubHub
	logger *slog.Logger
}

func (h syncSignalHub) Logger() *slog.Logger { return h.logger }

func TestAddWebSocketSystemResetsFailedZfsFetchState(t *testing.T) {
	t.Setenv("BESZEL_HUB_DISABLE_SSH", "true")

	sys, app := newTestSystemWithHub(t)
	record, err := app.FindRecordById("systems", sys.Id)
	require.NoError(t, err)
	// Suppress unrelated system-stat requests while exercising reconnects.
	record.Set("status", paused)
	require.NoError(t, app.SaveNoValidate(record))

	syncDone := make(chan struct{}, 2)
	sm := NewSystemManager(syncSignalHub{
		stubHub: stubHub{app},
		logger:  slog.New(syncSignalHandler{done: syncDone}),
	})
	t.Cleanup(func() {
		sm.cancel()
		sm.RemoveAllSystems()
	})

	version := semver.MustParse("0.20.0")
	reconnect := func() *System {
		t.Helper()
		require.NoError(t, sm.AddWebSocketSystem(sys.Id, version, ws.NewWsConnection(nil, version)))
		// Wait for the background syncPendingNetworkMonitors goroutine to finish before continuing or tearing down.
		select {
		case <-syncDone:
		case <-time.After(3 * time.Second):
			t.Fatal("background monitor sync did not finish")
		}
		activeSys, err := sm.GetSystem(sys.Id)
		require.NoError(t, err)
		return activeSys
	}

	// Failed ZFS cooldown should be cleared on WebSocket reconnect.
	sm.zfsFetchMap.Set(sys.Id, zfsFetchState{LastAttempt: time.Now().UnixMilli(), Successful: false}, time.Hour)
	activeSys := reconnect()
	_, ok := sm.zfsFetchMap.GetOk(sys.Id)
	assert.False(t, ok, "expected failed zfs fetch state to be cleared on websocket reconnect")
	assert.True(t, activeSys.shouldFetchZfs(), "expected reconnected system to retry zfs fetch immediately")

	// Successful ZFS cooldown should be preserved on WebSocket reconnect.
	activeSys.recordZfsFetchResult(nil, 2)
	assert.False(t, activeSys.shouldFetchZfs(), "expected zfs fetch to be throttled after a successful fetch")
	activeSys = reconnect()
	state, ok := sm.zfsFetchMap.GetOk(sys.Id)
	assert.True(t, ok, "expected successful zfs fetch state to be preserved on websocket reconnect")
	assert.True(t, state.Successful, "expected successful zfs fetch flag to remain true")
	assert.False(t, activeSys.shouldFetchZfs(), "expected successful zfs cooldown to remain active after reconnect")
}

func TestSaveZfsPoolsCompleteEmptyPrunesFinalPool(t *testing.T) {
	sys, app := newTestSystemWithHub(t)
	require.NoError(t, sys.saveZfsPools(&zfs.ZfsData{
		Complete: true,
		Pools:    []*zfs.PoolDetail{{Name: "tank", Health: "ONLINE", Status: "One or more devices has experienced an unrecoverable error."}},
	}))
	records, err := app.FindRecordsByFilter("zfs_pools", "system={:system}", "", 0, 0, map[string]any{"system": sys.Id})
	require.NoError(t, err)
	require.Len(t, records, 1)
	assert.Equal(t, "One or more devices has experienced an unrecoverable error.", records[0].GetString("status"))
	assert.False(t, records[0].GetDateTime("details_updated").Time().IsZero())

	require.NoError(t, sys.saveZfsPools(&zfs.ZfsData{Complete: true}))
	records, err = app.FindRecordsByFilter("zfs_pools", "system={:system}", "", 0, 0, map[string]any{"system": sys.Id})
	require.NoError(t, err)
	assert.Empty(t, records)
}

func TestSaveZfsPoolsIncompletePreservesRecords(t *testing.T) {
	sys, app := newTestSystemWithHub(t)
	require.NoError(t, sys.saveZfsPools(&zfs.ZfsData{
		Complete: true,
		Pools:    []*zfs.PoolDetail{{Name: "tank", Health: "ONLINE"}},
	}))
	assert.ErrorIs(t, sys.saveZfsPools(&zfs.ZfsData{}), errIncompleteZfsData)
	records, err := app.FindRecordsByFilter("zfs_pools", "system={:system}", "", 0, 0, map[string]any{"system": sys.Id})
	require.NoError(t, err)
	assert.Len(t, records, 1)
}

func TestSavePartialBackendInventory(t *testing.T) {
	keys := map[string]string{"zfs": "tank", "btrfs": "b:uuid", "lvm": "l:uuid"}
	for _, healthy := range []string{"zfs", "btrfs", "lvm"} {
		t.Run(healthy, func(t *testing.T) {
			sys, app := newTestSystemWithHub(t)
			healthyKey, failedKey := keys[healthy], keys["zfs"]
			if healthy == "zfs" {
				failedKey = keys["btrfs"]
			}
			initial := &zfs.ZfsData{Complete: true, Pools: []*zfs.PoolDetail{
				{Name: healthyKey, Alloc: 10}, {Name: failedKey, Alloc: 10},
			}}
			require.NoError(t, sys.saveZfsPools(initial))
			failedID := MakeStableHashId(sys.Id, failedKey)
			before, err := app.FindRecordById("zfs_pools", failedID)
			require.NoError(t, err)
			partial := &zfs.ZfsData{CompleteBackends: []string{healthy}, Pools: []*zfs.PoolDetail{
				{Name: healthyKey, Alloc: 20}, {Name: failedKey, Alloc: 99},
			}}
			assert.ErrorIs(t, sys.saveZfsPools(partial), errIncompleteZfsData)
			fresh, err := app.FindRecordById("zfs_pools", MakeStableHashId(sys.Id, healthyKey))
			require.NoError(t, err)
			assert.EqualValues(t, 20, fresh.GetInt("alloc"))
			cached, err := app.FindRecordById("zfs_pools", failedID)
			require.NoError(t, err)
			assert.EqualValues(t, 10, cached.GetInt("alloc"))
			assert.Equal(t, before.GetDateTime("details_updated"), cached.GetDateTime("details_updated"))
			// An empty successful backend can prune, even while the other fails.
			partial.Pools = nil
			assert.ErrorIs(t, sys.saveZfsPools(partial), errIncompleteZfsData)
			records, err := app.FindRecordsByFilter("zfs_pools", "system={:system}", "", 0, 0, map[string]any{"system": sys.Id})
			require.NoError(t, err)
			require.Len(t, records, 1)
			assert.Equal(t, failedKey, records[0].GetString("name"))
			require.NoError(t, sys.saveZfsPools(&zfs.ZfsData{Complete: true}))
		})
	}
}

func TestSyncZfsPoolHealthWritesOnlyTransitions(t *testing.T) {
	sys, app := newTestSystemWithHub(t)
	collection, err := app.FindCachedCollectionByNameOrId("zfs_pools")
	require.NoError(t, err)

	require.NoError(t, sys.syncZfsPoolHealth(app, map[string]*system.ZfsPool{
		"tank": {Total: 100, Used: 25, Health: "ONLINE"},
	}))
	record, err := app.FindRecordById(collection, MakeStableHashId(sys.Id, "tank"))
	require.NoError(t, err)
	firstUpdated := record.GetDateTime("updated")
	assert.Equal(t, "ONLINE", record.GetString("health"))
	assert.EqualValues(t, 100*1024*1024*1024, record.GetInt("size"))

	require.NoError(t, sys.syncZfsPoolHealth(app, map[string]*system.ZfsPool{
		"tank": {Total: 100, Used: 30, Health: "ONLINE"},
	}))
	record, err = app.FindRecordById(collection, record.Id)
	require.NoError(t, err)
	assert.Equal(t, firstUpdated, record.GetDateTime("updated"))

	require.NoError(t, sys.syncZfsPoolHealth(app, map[string]*system.ZfsPool{
		"tank": {Total: 100, Used: 30, Health: "DEGRADED"},
	}))
	record, err = app.FindRecordById(collection, record.Id)
	require.NoError(t, err)
	assert.Equal(t, "DEGRADED", record.GetString("health"))
}

func TestZfsRawCapacityPersistence(t *testing.T) {
	sys, app := newTestSystemWithHub(t)
	require.NoError(t, sys.saveZfsPools(&zfs.ZfsData{Complete: true, Pools: []*zfs.PoolDetail{{Name: "btrfs", Size: 200, Alloc: 10, Raw: true}}}))
	record, err := app.FindRecordById("zfs_pools", MakeStableHashId(sys.Id, "btrfs"))
	require.NoError(t, err)
	require.True(t, record.GetBool("raw"))
	require.NoError(t, sys.syncZfsPoolHealth(app, map[string]*system.ZfsPool{"btrfs": {Total: 1, Used: 0.25}}))
	record, err = app.FindRecordById("zfs_pools", record.Id)
	require.NoError(t, err)
	assert.False(t, record.GetBool("raw"))
	assert.EqualValues(t, 1024*1024*1024, record.GetInt("size"))
}

func TestBtrfsDisplayNameKeepsRecordIdentity(t *testing.T) {
	sys, app := newTestSystemWithHub(t)
	key := "b:11111111-1111-4111-8111-111111111111"
	require.NoError(t, sys.syncZfsPoolHealth(app, map[string]*system.ZfsPool{
		key:    {DisplayName: "tank", Health: "ONLINE"},
		"tank": {Health: "ONLINE"},
	}))
	id := MakeStableHashId(sys.Id, key)
	record, err := app.FindRecordById("zfs_pools", id)
	require.NoError(t, err)
	assert.Equal(t, "tank", record.GetString("display_name"))
	require.NoError(t, sys.syncZfsPoolHealth(app, map[string]*system.ZfsPool{key: {DisplayName: "renamed", Health: "ONLINE"}}))
	record, err = app.FindRecordById("zfs_pools", id)
	require.NoError(t, err)
	assert.Equal(t, key, record.GetString("name"))
	assert.Equal(t, "renamed", record.GetString("display_name"))
	require.NoError(t, sys.saveZfsPools(&zfs.ZfsData{Complete: true, Pools: []*zfs.PoolDetail{
		{Name: key, DisplayName: "detail name", Health: "ONLINE"}, {Name: "tank", Health: "ONLINE"},
	}}))
	record, err = app.FindRecordById("zfs_pools", id)
	require.NoError(t, err)
	assert.Equal(t, "detail name", record.GetString("display_name"))
	_, err = app.FindRecordById("zfs_pools", MakeStableHashId(sys.Id, "tank"))
	require.NoError(t, err)
}
