//go:build testing

package systems

import (
	"context"
	"net/http"
	"net/http/httptest"
	"strings"
	"sync/atomic"
	"testing"
	"time"

	"ganigeorgiev.com/pocketbase/pocketbase/core"
	pbtests "ganigeorgiev.com/pocketbase/pocketbase/tests"
	"github.com/blang/semver"
	"github.com/fxamacker/cbor/v2"
	"github.com/henrygd/beszel/internal/common"
	"github.com/henrygd/beszel/internal/entities/monitor"
	"github.com/henrygd/beszel/internal/entities/smart"
	esystem "github.com/henrygd/beszel/internal/entities/system"
	"github.com/henrygd/beszel/internal/entities/zfs"
	"github.com/henrygd/beszel/internal/hub/expirymap"
	"github.com/henrygd/beszel/internal/hub/ws"
	"github.com/lxzan/gws"
	"github.com/stretchr/testify/assert"
	"github.com/stretchr/testify/require"
)

// fixedResponseAgent answers every request for a known action with the same payload.
type fixedResponseAgent struct {
	gws.BuiltinEventHandler
	responses map[common.WebSocketAction]any
	requests  atomic.Int32
}

func (a *fixedResponseAgent) OnMessage(conn *gws.Conn, message *gws.Message) {
	defer message.Close()
	var req common.HubRequest[cbor.RawMessage]
	if err := cbor.Unmarshal(message.Bytes(), &req); err != nil {
		return
	}
	payload, ok := a.responses[req.Action]
	if !ok {
		return
	}
	a.requests.Add(1)
	data, _ := cbor.Marshal(payload)
	response, _ := cbor.Marshal(common.AgentResponse{Id: req.Id, Data: data})
	_ = conn.WriteMessage(gws.OpcodeBinary, response)
}

// connectTestAgent returns the hub side of a WebSocket connection to agent.
func connectTestAgent(t *testing.T, agent gws.Event) *ws.WsConn {
	t.Helper()
	connections := make(chan *ws.WsConn, 1)
	upgrader := gws.NewUpgrader(&monitorSyncServer{}, nil)
	server := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		conn, err := upgrader.Upgrade(w, r)
		if err != nil {
			t.Error(err)
			return
		}
		wsConn := ws.NewWsConnection(conn, semver.MustParse("0.20.0"))
		conn.Session().Store("wsConn", wsConn)
		connections <- wsConn
		conn.ReadLoop()
	}))
	t.Cleanup(server.Close)
	conn, _, err := gws.NewClient(agent, &gws.ClientOption{Addr: "ws" + strings.TrimPrefix(server.URL, "http")})
	require.NoError(t, err)
	t.Cleanup(func() { _ = conn.NetConn().Close() })
	go conn.ReadLoop()
	select {
	case wsConn := <-connections:
		return wsConn
	case <-time.After(3 * time.Second):
		t.Fatal("websocket connection was not established")
		return nil
	}
}

// faultyHub panics at the chosen points of an update, to check which of them
// mark a system down and that none of them end the updater.
type faultyHub struct {
	stubHub
	panics          *atomic.Int32
	store           bool // storing the agent's data, before anything is committed
	setDown         bool // saving the system record as down
	networkAlerts   bool // network monitor alerts, after the commit
	systemAlerts    bool // system alerts, from the after-update hook
	containerAlerts bool // container alerts, from the after-update hook
	statusAlerts    bool // status alerts, from the after-update hook
	// beforeDetailSave runs when a SMART or ZFS save starts, after the agent fetch.
	beforeDetailSave func()
}

func (h faultyHub) fault(enabled bool, where string) {
	if enabled {
		h.panics.Add(1)
		panic("injected panic in " + where)
	}
}

func (h faultyHub) RunInTransaction(fn func(core.App) error) error {
	h.fault(h.store, "store")
	return h.stubHub.RunInTransaction(fn)
}

func (h faultyHub) SaveNoValidate(model core.Model) error {
	if record, ok := model.(*core.Record); ok && record.Collection().Name == "systems" && record.GetString("status") == down {
		h.fault(h.setDown, "set down")
	}
	return h.stubHub.SaveNoValidate(model)
}

func (h faultyHub) HandleNetworkMonitorAlerts(record *core.Record, results map[string]monitor.Result) error {
	h.fault(h.networkAlerts, "network monitor alerts")
	return h.stubHub.HandleNetworkMonitorAlerts(record, results)
}

func (h faultyHub) HandleSystemAlerts(record *core.Record, data *esystem.CombinedData) error {
	h.fault(h.systemAlerts, "system alerts")
	return h.stubHub.HandleSystemAlerts(record, data)
}

func (h faultyHub) HandleContainerAlerts(record *core.Record, data *esystem.CombinedData, fetchLogs func(string) (string, error)) error {
	h.fault(h.containerAlerts, "container alerts")
	return h.stubHub.HandleContainerAlerts(record, data, fetchLogs)
}

func (h faultyHub) HandleStatusAlerts(status string, record *core.Record) error {
	h.fault(h.statusAlerts, "status alerts")
	return h.stubHub.HandleStatusAlerts(status, record)
}

func (h faultyHub) FindCachedCollectionByNameOrId(nameOrId string) (*core.Collection, error) {
	if h.beforeDetailSave != nil && (nameOrId == "smart_devices" || nameOrId == "zfs_pools") {
		h.beforeDetailSave()
	}
	return h.stubHub.FindCachedCollectionByNameOrId(nameOrId)
}

func systemStatus(t *testing.T, app core.App, systemID string) string {
	t.Helper()
	record, err := app.FindRecordById("systems", systemID)
	require.NoError(t, err)
	return record.GetString("status")
}

func emptyDataAgent() *fixedResponseAgent {
	return &fixedResponseAgent{responses: map[common.WebSocketAction]any{common.GetData: esystem.CombinedData{}}}
}

// startUpdater runs sys under a manager backed by hub, with the agent connected
// over WebSocket so the first update starts immediately.
func startUpdater(t *testing.T, sys *System, hub hubLike) *ws.WsConn {
	t.Helper()
	sm := NewSystemManager(hub)
	t.Cleanup(sm.RemoveAllSystems)
	conn := connectTestAgent(t, emptyDataAgent())
	sys.WsConn = conn
	sys.Host = "127.0.0.1"
	require.NoError(t, sm.AddSystem(sys))
	return conn
}

func TestSafeUpdateRecoversPanic(t *testing.T) {
	sys, app := newTestSystemWithHub(t)
	sys.manager.hub = faultyHub{stubHub: stubHub{app}, panics: &atomic.Int32{}, store: true}
	sys.WsConn = connectTestAgent(t, emptyDataAgent())

	// A second round proves the panic released what update holds, such as
	// recordsMu, so the updater can keep polling on the next tick.
	for range 2 {
		done := make(chan error, 1)
		go func() { done <- sys.safeUpdate() }()
		select {
		case err := <-done:
			require.ErrorContains(t, err, "recovered from panic in system update")
		case <-time.After(5 * time.Second):
			t.Fatal("update did not return after a recovered panic")
		}
	}
}

// A panic used to end the updater with the system still up in the database, so
// it was never polled, marked down or alerted on again until a restart.
func TestUpdatePanicMarksSystemDown(t *testing.T) {
	sys, app := newTestSystemWithHub(t)
	panics := &atomic.Int32{}
	conn := startUpdater(t, sys, faultyHub{stubHub: stubHub{app}, panics: panics, store: true})

	require.Eventually(t, func() bool {
		return panics.Load() > 0 && systemStatus(t, app, sys.Id) == down
	}, 5*time.Second, 10*time.Millisecond, "a panic while storing data should mark the system down")
	assert.True(t, sys.manager.HasSystem(sys.Id), "system should stay managed")
	assert.NoError(t, sys.ctx.Err(), "updater context should not be cancelled")

	// The loop must still be serving its channels: bring the record back up and
	// signal a lost connection, which only a live updater turns into down again.
	record, err := app.FindRecordById("systems", sys.Id)
	require.NoError(t, err)
	record.Set("status", up)
	require.NoError(t, app.SaveNoValidate(record))
	conn.DownChan <- struct{}{}
	require.Eventually(t, func() bool {
		return systemStatus(t, app, sys.Id) == down
	}, 5*time.Second, 10*time.Millisecond, "updater should still be running after the panic")
}

// Marking the system down runs from the updater loop too, so a panic there must
// not end the loop either.
func TestSetDownPanicKeepsUpdaterRunning(t *testing.T) {
	sys, app := newTestSystemWithHub(t)
	panics := &atomic.Int32{}
	conn := startUpdater(t, sys, faultyHub{stubHub: stubHub{app}, panics: panics, store: true, setDown: true})

	// The first update panics while storing, then again while marking the system down.
	require.Eventually(t, func() bool { return panics.Load() == 2 }, 5*time.Second, 10*time.Millisecond)

	// Only a live loop picks up the lost connection and tries to mark it down again.
	conn.DownChan <- struct{}{}
	require.Eventually(t, func() bool { return panics.Load() == 3 }, 5*time.Second, 10*time.Millisecond,
		"updater should still be running after a panic in setDown")
	assert.NoError(t, sys.ctx.Err(), "updater context should not be cancelled")
}

// Alerts are evaluated on data that is already stored. A panic there must not
// mark a reachable system down: it would flip down and back up on every tick,
// and the pending down alert would be cancelled before it could fire. Only the
// returned error tells the cases apart: the status stays up either way within
// a single update.
func TestAlertPanicKeepsSystemUp(t *testing.T) {
	for _, point := range []string{"network monitor alerts", "system alerts", "container alerts", "status alerts"} {
		t.Run(point, func(t *testing.T) {
			sys, app := newTestSystemWithHub(t)
			h := faultyHub{
				stubHub:         stubHub{app},
				panics:          &atomic.Int32{},
				networkAlerts:   point == "network monitor alerts",
				systemAlerts:    point == "system alerts",
				containerAlerts: point == "container alerts",
				statusAlerts:    point == "status alerts",
			}
			sm := NewSystemManager(h)
			t.Cleanup(sm.RemoveAllSystems)
			// System alerts run from the after-update hook, as in production.
			sm.bindEventHooks()
			sys.manager = sm
			sm.systems.Set(sys.Id, sys)
			sys.WsConn = connectTestAgent(t, emptyDataAgent())

			require.NoError(t, sys.safeUpdate())
			assert.EqualValues(t, 1, h.panics.Load(), "the alert handler should have panicked")
			assert.Equal(t, up, systemStatus(t, app, sys.Id))
		})
	}
}

// detailFetch describes the SMART and ZFS fetch-and-save paths for tests that
// run the same scenario through both.
type detailFetch struct {
	name         string
	action       common.WebSocketAction
	response     any
	fetchAndSave func(*System) error
	// recorded reports whether a fetch result was recorded, and whether it was a success.
	recorded func(*System) (recorded, successful bool)
}

func detailFetches() []detailFetch {
	return []detailFetch{
		{
			name:   "smart",
			action: common.GetSmartData,
			response: smart.SmartDataResponse{
				Data:     map[string]smart.SmartData{"/dev/sda": {DiskName: "/dev/sda", DiskType: "sat"}},
				Complete: true,
			},
			fetchAndSave: (*System).FetchAndSaveSmartDevices,
			recorded: func(sys *System) (bool, bool) {
				state, ok := sys.manager.smartFetchMap.GetOk(sys.Id)
				return ok, state.Successful
			},
		},
		{
			name:         "zfs",
			action:       common.GetZfsData,
			response:     zfs.ZfsData{Complete: true, Pools: []*zfs.PoolDetail{{Name: "tank", Health: "ONLINE"}}},
			fetchAndSave: func(sys *System) error { return sys.FetchAndSaveZfsPools(false) },
			recorded: func(sys *System) (bool, bool) {
				state, ok := sys.manager.zfsFetchMap.GetOk(sys.Id)
				return ok, state.Successful
			},
		},
	}
}

// newDetailFetchSystem returns a system whose agent answers tt's fetch.
func newDetailFetchSystem(t *testing.T, tt detailFetch) (*System, *pbtests.TestApp, *fixedResponseAgent) {
	t.Helper()
	sys, app := newTestSystemWithHub(t)
	sys.manager.zfsFetchMap = expirymap.New[zfsFetchState](time.Hour)
	t.Cleanup(sys.manager.zfsFetchMap.StopCleaner)
	agent := &fixedResponseAgent{responses: map[common.WebSocketAction]any{tt.action: tt.response}}
	sys.WsConn = connectTestAgent(t, agent)
	sys.setAgentVersion(semver.MustParse("0.20.0"))
	return sys, app, agent
}

// Regression test for #2154: the hub started shutting down while a background
// SMART save was running. PocketBase cleared its bootstrap state, the save hit
// a nil database handle, and the panic took the hub down.
func TestFetchAndSaveSurvivesShutdownDuringSave(t *testing.T) {
	for _, tt := range detailFetches() {
		t.Run(tt.name, func(t *testing.T) {
			sys, app, agent := newDetailFetchSystem(t, tt)
			var cancel context.CancelFunc
			sys.ctx, cancel = context.WithCancel(context.Background())
			t.Cleanup(cancel)
			// What the hub's shutdown does: cancel the systems, then clear the app.
			sys.manager.hub = faultyHub{stubHub: stubHub{app}, panics: &atomic.Int32{}, beforeDetailSave: func() {
				cancel()
				require.NoError(t, app.ClearBootstrap())
			}}

			var err error
			require.NotPanics(t, func() { err = tt.fetchAndSave(sys) })
			require.ErrorContains(t, err, "recovered from panic", "the save should hit the closed database")
			assert.EqualValues(t, 1, agent.requests.Load(), "fetch should reach the agent")
			recorded, _ := tt.recorded(sys)
			assert.False(t, recorded, "nothing should be recorded once shutdown has begun")
		})
	}
}

// A panic while saving still counts as a failed fetch. Without the cooldown it
// records, every update would fetch from the agent again, once a minute
// instead of once per SMART or ZFS interval.
func TestFetchAndSavePanicRecordsFailedFetch(t *testing.T) {
	for _, tt := range detailFetches() {
		t.Run(tt.name, func(t *testing.T) {
			sys, app, _ := newDetailFetchSystem(t, tt)
			sys.manager.hub = faultyHub{stubHub: stubHub{app}, panics: &atomic.Int32{}, store: true}

			require.ErrorContains(t, tt.fetchAndSave(sys), "recovered from panic")
			recorded, successful := tt.recorded(sys)
			assert.True(t, recorded, "the failed fetch should be recorded")
			assert.False(t, successful)
		})
	}
}

func countRecords(t *testing.T, app core.App, collection, systemID string) int {
	t.Helper()
	records, err := app.FindRecordsByFilter(collection, "system = {:system}", "", -1, 0, map[string]any{"system": systemID})
	require.NoError(t, err)
	return len(records)
}

// The agent fetch ignores the system context and can take up to a minute, so
// the check that keeps a removed system out of the database has to come after
// it. Cancelling before the call shows the fetch still runs and the save does not.
func TestFetchAndSaveSkipsSaveWhenCancelled(t *testing.T) {
	t.Run("smart", func(t *testing.T) {
		sys, app := newTestSystemWithHub(t)
		agent := &fixedResponseAgent{responses: map[common.WebSocketAction]any{
			common.GetSmartData: smart.SmartDataResponse{
				Data:     map[string]smart.SmartData{"/dev/sda": {DiskName: "/dev/sda", DiskType: "sat"}},
				Complete: true,
			},
		}}
		sys.WsConn = connectTestAgent(t, agent)
		sys.setAgentVersion(semver.MustParse("0.20.0"))
		var cancel context.CancelFunc
		sys.ctx, cancel = context.WithCancel(context.Background())
		cancel()

		require.ErrorIs(t, sys.FetchAndSaveSmartDevices(), context.Canceled)
		assert.EqualValues(t, 1, agent.requests.Load(), "fetch should still reach the agent")
		assert.Zero(t, countRecords(t, app, "smart_devices", sys.Id), "nothing should be saved")
		_, ok := sys.manager.smartFetchMap.GetOk(sys.Id)
		assert.False(t, ok, "a cancelled fetch should not record a result")
	})

	t.Run("zfs", func(t *testing.T) {
		sys, app := newTestSystemWithHub(t)
		sys.manager.zfsFetchMap = expirymap.New[zfsFetchState](time.Hour)
		t.Cleanup(sys.manager.zfsFetchMap.StopCleaner)
		agent := &fixedResponseAgent{responses: map[common.WebSocketAction]any{
			common.GetZfsData: zfs.ZfsData{Complete: true, Pools: []*zfs.PoolDetail{{Name: "tank", Health: "ONLINE"}}},
		}}
		sys.WsConn = connectTestAgent(t, agent)
		sys.setAgentVersion(semver.MustParse("0.20.0"))
		var cancel context.CancelFunc
		sys.ctx, cancel = context.WithCancel(context.Background())
		cancel()

		require.ErrorIs(t, sys.FetchAndSaveZfsPools(false), context.Canceled)
		assert.EqualValues(t, 1, agent.requests.Load(), "fetch should still reach the agent")
		assert.Zero(t, countRecords(t, app, "zfs_pools", sys.Id), "nothing should be saved")
		_, ok := sys.manager.zfsFetchMap.GetOk(sys.Id)
		assert.False(t, ok, "a cancelled fetch should not record a result")
	})
}
