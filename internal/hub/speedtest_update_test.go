//go:build testing

package hub

import (
	"net/http"
	"net/http/httptest"
	"strings"
	"testing"
	"time"

	"ganigeorgiev.com/pocketbase/pocketbase/core"
	"github.com/fxamacker/cbor/v2"
	"github.com/henrygd/beszel"
	"github.com/henrygd/beszel/internal/common"
	"github.com/henrygd/beszel/internal/entities/monitor"
	"github.com/henrygd/beszel/internal/entities/speedtest"
	"github.com/henrygd/beszel/internal/hub/ws"
	"github.com/lxzan/gws"

	"github.com/stretchr/testify/assert"
	"github.com/stretchr/testify/require"
)

// speedtestAgent is a fake WebSocket agent that records the speedtest deletes it
// receives. It answers speedtest syncs unless it is told to hang on deletes.
type speedtestAgent struct {
	gws.BuiltinEventHandler
	deletes     chan string
	hangDeletes bool
}

func (a *speedtestAgent) OnMessage(conn *gws.Conn, message *gws.Message) {
	defer message.Close()
	var req common.HubRequest[cbor.RawMessage]
	if err := cbor.Unmarshal(message.Bytes(), &req); err != nil || req.Action != common.SyncSpeedtests {
		return
	}
	var data speedtest.SyncRequest
	if err := cbor.Unmarshal(req.Data, &data); err != nil {
		return
	}
	if data.Action == monitor.SyncActionDelete {
		a.deletes <- data.Config.ID
		if a.hangDeletes {
			return
		}
	}
	resp := common.AgentResponse{Id: req.Id}
	resp.Data, _ = cbor.Marshal(struct{}{})
	response, _ := cbor.Marshal(resp)
	_ = conn.WriteMessage(gws.OpcodeBinary, response)
}

// connectSpeedtestAgent registers the system with the hub as connected to a fake agent.
func connectSpeedtestAgent(t *testing.T, hub *Hub, system *core.Record, agent *speedtestAgent) {
	t.Helper()
	agent.deletes = make(chan string, 4)
	connections := make(chan *ws.WsConn, 1)
	server := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		conn, err := ws.GetUpgrader().Upgrade(w, r)
		if err != nil {
			t.Error(err)
			return
		}
		wsConn := ws.NewWsConnection(conn, beszel.MinVersionSpeedtests)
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
		require.NoError(t, hub.sm.AddWebSocketSystem(system.Id, beszel.MinVersionSpeedtests, wsConn))
	case <-time.After(3 * time.Second):
		t.Fatal("websocket connection was not established")
	}
}

func createSpeedtestSystem(t *testing.T, hub *Hub, name string, user *core.Record) *core.Record {
	t.Helper()
	system, err := createTestRecord(hub, "systems", map[string]any{
		"name": name, "host": name, "port": "45876", "status": "paused", "users": []string{user.Id},
	})
	require.NoError(t, err)
	return system
}

func TestUpdateSpeedtestSystemAuthorization(t *testing.T) {
	hub, testApp, err := createTestHub(t)
	require.NoError(t, err)
	defer cleanupTestHub(hub, testApp)
	require.NoError(t, setCollectionAuthSettings(hub))
	bindSpeedtestsEvents(hub)

	alice, err := createTestUser(hub)
	require.NoError(t, err)
	bob, err := createTestRecord(hub, "users", map[string]any{"email": "bob@example.com", "password": "password123"})
	require.NoError(t, err)
	aliceSystem := createSpeedtestSystem(t, hub, "alice-a", alice)
	aliceOtherSystem := createSpeedtestSystem(t, hub, "alice-b", alice)
	bobSystem := createSpeedtestSystem(t, hub, "bob", bob)

	record, err := createTestRecord(hub, "speedtests", map[string]any{"system": aliceSystem.Id, "schedule": "0 * * * *", "enabled": true})
	require.NoError(t, err)
	url := "/api/collections/speedtests/records/" + record.Id

	status, body := speedtestAPIRequest(t, hub, alice, http.MethodPatch, url, map[string]any{"system": bobSystem.Id})
	assert.Equal(t, http.StatusForbidden, status, body)
	records, err := hub.FindAllRecords("speedtests")
	require.NoError(t, err)
	require.Len(t, records, 1)
	assert.Equal(t, record.Id, records[0].Id)
	assert.Equal(t, aliceSystem.Id, records[0].GetString("system"))

	status, body = speedtestAPIRequest(t, hub, alice, http.MethodPatch, url, map[string]any{"system": aliceOtherSystem.Id})
	assert.Equal(t, http.StatusOK, status, body)
	records, err = hub.FindAllRecords("speedtests")
	require.NoError(t, err)
	require.Len(t, records, 1)
	assert.Equal(t, aliceOtherSystem.Id, records[0].GetString("system"))
}

func TestMovingSpeedtestDeletesItFromOldAgent(t *testing.T) {
	hub, testApp, err := createTestHub(t)
	require.NoError(t, err)
	defer cleanupTestHub(hub, testApp)
	bindSpeedtestsEvents(hub)

	user, err := createTestUser(hub)
	require.NoError(t, err)
	oldSystem := createSpeedtestSystem(t, hub, "old", user)
	newSystem := createSpeedtestSystem(t, hub, "new", user)
	record, err := createTestRecord(hub, "speedtests", map[string]any{"system": oldSystem.Id, "schedule": "0 * * * *", "enabled": true})
	require.NoError(t, err)
	oldAgent, newAgent := &speedtestAgent{}, &speedtestAgent{}
	connectSpeedtestAgent(t, hub, oldSystem, oldAgent)
	connectSpeedtestAgent(t, hub, newSystem, newAgent)

	status, body := speedtestAPIRequest(t, hub, user, http.MethodPatch, "/api/collections/speedtests/records/"+record.Id, map[string]any{"system": newSystem.Id})
	require.Equal(t, http.StatusOK, status, body)

	select {
	case id := <-oldAgent.deletes:
		assert.Equal(t, record.Id, id)
	case id := <-newAgent.deletes:
		t.Fatalf("delete of %s was sent to the new system's agent", id)
	case <-time.After(3 * time.Second):
		t.Fatal("the old agent did not receive a delete")
	}
}

// Batch requests hold the only write connection, so an update must not wait for the agent.
func TestPausingSpeedtestDoesNotWaitForAgent(t *testing.T) {
	hub, testApp, err := createTestHub(t)
	require.NoError(t, err)
	defer cleanupTestHub(hub, testApp)
	bindSpeedtestsEvents(hub)

	user, err := createTestUser(hub)
	require.NoError(t, err)
	system := createSpeedtestSystem(t, hub, "slow", user)
	record, err := createTestRecord(hub, "speedtests", map[string]any{"system": system.Id, "schedule": "0 * * * *", "enabled": true})
	require.NoError(t, err)
	agent := &speedtestAgent{hangDeletes: true}
	connectSpeedtestAgent(t, hub, system, agent)

	start := time.Now()
	status, body := speedtestAPIRequest(t, hub, user, http.MethodPatch, "/api/collections/speedtests/records/"+record.Id, map[string]any{"enabled": false})
	require.Equal(t, http.StatusOK, status, body)
	assert.Less(t, time.Since(start), 3*time.Second, "the update waited for the agent")
	select {
	case id := <-agent.deletes:
		assert.Equal(t, record.Id, id)
	case <-time.After(3 * time.Second):
		t.Fatal("the agent did not receive the delete")
	}
}
