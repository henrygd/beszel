//go:build testing

package mcp_test

import (
	"context"
	"encoding/json"
	"fmt"
	"net/http"
	"net/http/httptest"
	"strings"
	"testing"
	"time"

	"ganigeorgiev.com/pocketbase/dbx"
	"ganigeorgiev.com/pocketbase/pocketbase/apis"
	"ganigeorgiev.com/pocketbase/pocketbase/core"
	"ganigeorgiev.com/pocketbase/pocketbase/tools/types"
	beszelTests "github.com/henrygd/beszel/internal/tests"
	mcpsdk "github.com/modelcontextprotocol/go-sdk/mcp"
	"github.com/stretchr/testify/require"
)

// mcpServer builds the hub router mux (including the /mcp route) and returns
// a real HTTP server for it.
func mcpServer(t *testing.T, hub *beszelTests.TestHub) *httptest.Server {
	t.Helper()
	baseRouter, err := apis.NewRouter(hub.TestApp)
	require.NoError(t, err)
	serveEvent := new(core.ServeEvent)
	serveEvent.App = hub.TestApp
	serveEvent.Router = baseRouter
	require.NoError(t, hub.TestApp.OnServe().Trigger(serveEvent, func(e *core.ServeEvent) error {
		return e.Next()
	}))
	mux, err := serveEvent.Router.BuildMux()
	require.NoError(t, err)
	server := httptest.NewServer(mux)
	t.Cleanup(server.Close)
	return server
}

// mcpClient connects an MCP client to the hub's /mcp endpoint with the
// authorization token set on every request, like real MCP clients do.
func mcpClient(t *testing.T, serverURL string, token string) *mcpsdk.ClientSession {
	t.Helper()
	client := mcpsdk.NewClient(&mcpsdk.Implementation{Name: "beszel-mcp-test", Version: "1.0.0"}, nil)
	transport := &mcpsdk.StreamableClientTransport{
		Endpoint: serverURL + "/mcp",
		HTTPClient: &http.Client{Transport: authRoundTripper{
			token: token,
			base:  http.DefaultTransport,
		}},
		DisableStandaloneSSE: true,
	}
	session, err := client.Connect(context.Background(), transport, nil)
	require.NoError(t, err)
	t.Cleanup(func() { _ = session.Close() })
	return session
}

type authRoundTripper struct {
	token string
	base  http.RoundTripper
}

func (a authRoundTripper) RoundTrip(req *http.Request) (*http.Response, error) {
	req = req.Clone(req.Context())
	if a.token != "" {
		req.Header.Set("Authorization", a.token)
	}
	return a.base.RoundTrip(req)
}

// createSystem adds a system owned by userId with the given name.
// Values are applied after creation because the hub's create hook resets
// info and status for new system records.
func createSystem(t *testing.T, hub *beszelTests.TestHub, name string, userId string) *core.Record {
	t.Helper()
	system, err := beszelTests.CreateRecord(hub, "systems", map[string]any{
		"name":  name,
		"host":  "127.0.0.1",
		"port":  "33914",
		"users": []string{userId},
	})
	require.NoError(t, err)
	// hardware details reported by the agent (id matches the system id)
	_, err = beszelTests.CreateRecord(hub, "system_details", map[string]any{
		"id":       system.Id,
		"system":   system.Id,
		"hostname": name,
		"cpu":      "Test CPU 9000",
		"cores":    8,
		"threads":  16,
		"memory":   8589934592,
		"arch":     "x86_64",
		"os_name":  "Debian GNU/Linux 12",
	})
	require.NoError(t, err)
	system.Set("status", "up")
	// "b" is the deprecated Info.Bandwidth (MB/s) field, exercising the legacy
	// fallback path in newSystemSummary (BandwidthBytes unset)
	system.Set("info", map[string]any{"cpu": 42, "mp": 51, "dp": 33, "b": 1.5})
	require.NoError(t, hub.Save(system))
	reloaded, err := hub.FindRecordById("systems", system.Id)
	require.NoError(t, err)
	return reloaded
}

// createStatsRecord adds a 1m system_stats record for the system, with
// created set to the given number of minutes ago for deterministic ordering.
func createStatsRecord(t *testing.T, hub *beszelTests.TestHub, systemId string, stats map[string]any, minutesAgo int) {
	t.Helper()
	createHistoryRecord(t, hub, "system_stats", systemId, "1m", stats, minutesAgo)
}

// createHistoryRecord adds a system_stats or container_stats record of the
// given period, created the given number of minutes ago.
func createHistoryRecord(t *testing.T, hub *beszelTests.TestHub, collection string, systemId string, period string, stats any, minutesAgo int) {
	t.Helper()
	raw, err := json.Marshal(stats)
	require.NoError(t, err)
	record, err := beszelTests.CreateRecord(hub, collection, map[string]any{
		"system": systemId,
		"type":   period,
		"stats":  string(raw),
	})
	require.NoError(t, err)
	// created is an autodate field, so it is set after creation
	created := time.Now().UTC().Add(-time.Duration(minutesAgo) * time.Minute).Format(types.DefaultDateLayout)
	_, err = hub.DB().NewQuery("UPDATE " + collection + " SET created = {:created} WHERE id = {:id}").
		Bind(dbx.Params{"created": created, "id": record.Id}).Execute()
	require.NoError(t, err)
}

type testUser struct {
	Record *core.Record
	Token  string
}

// newTestUser creates a user and their auth token.
func newTestUser(t *testing.T, hub *beszelTests.TestHub, email string) testUser {
	t.Helper()
	user, err := beszelTests.CreateUser(hub, email, "password")
	require.NoError(t, err)
	token, err := user.NewAuthToken()
	require.NoError(t, err)
	return testUser{Record: user, Token: token}
}

// setupHub creates a test hub with the MCP route registered, two users and
// three systems (two for the first user), returning an httptest server for it.
func setupHub(t *testing.T) (*beszelTests.TestHub, testUser, testUser, *httptest.Server, *core.Record) {
	return setupHubWithShareAll(t, "false")
}

// setupHubWithShareAll is setupHub with an explicit SHARE_ALL_SYSTEMS value.
func setupHubWithShareAll(t *testing.T, shareAllSystems string) (*beszelTests.TestHub, testUser, testUser, *httptest.Server, *core.Record) {
	t.Helper()
	t.Setenv("BESZEL_HUB_MCP", "true")
	t.Setenv("BESZEL_HUB_SHARE_ALL_SYSTEMS", shareAllSystems)
	hub, err := beszelTests.NewTestHub(t.TempDir())
	require.NoError(t, err)
	t.Cleanup(hub.Cleanup)
	hub.StartHub()
	server := mcpServer(t, hub)

	user := newTestUser(t, hub, "mcp-user@example.com")
	other := newTestUser(t, hub, "mcp-other@example.com")
	userSystem := createSystem(t, hub, "user-system-1", user.Record.Id)
	createSystem(t, hub, "user-system-2", user.Record.Id)
	createSystem(t, hub, "other-system", other.Record.Id)
	return hub, user, other, server, userSystem
}

// callTool invokes a tool and returns its structured content, asserting the
// call did not end in a tool error.
func callTool(t *testing.T, session *mcpsdk.ClientSession, name string, args map[string]any) map[string]any {
	t.Helper()
	result, err := session.CallTool(context.Background(), &mcpsdk.CallToolParams{Name: name, Arguments: args})
	require.NoError(t, err)
	require.NotNil(t, result)
	require.False(t, result.IsError)
	require.NotNil(t, result.StructuredContent)
	// The SDK client decodes numbers as json.Number since v1.9; round-trip the
	// content so numbers are float64, as a JSON client sees them.
	raw, err := json.Marshal(result.StructuredContent)
	require.NoError(t, err)
	var content map[string]any
	require.NoError(t, json.Unmarshal(raw, &content))
	return content
}

// callToolError invokes a tool expecting a tool error result, returned as text.
func callToolError(t *testing.T, session *mcpsdk.ClientSession, name string, args map[string]any) string {
	t.Helper()
	result, err := session.CallTool(context.Background(), &mcpsdk.CallToolParams{Name: name, Arguments: args})
	require.NoError(t, err)
	require.NotNil(t, result)
	require.True(t, result.IsError)
	text := ""
	for _, content := range result.Content {
		if textContent, ok := content.(*mcpsdk.TextContent); ok {
			text += textContent.Text
		}
	}
	return text
}

func TestMcpNotRegistered(t *testing.T) {
	hub, err := beszelTests.NewTestHub(t.TempDir())
	require.NoError(t, err)
	t.Cleanup(hub.Cleanup)
	hub.StartHub()
	server := mcpServer(t, hub)
	res, err := http.Post(server.URL+"/mcp", "application/json", strings.NewReader("{}"))
	require.NoError(t, err)
	defer res.Body.Close()
	require.Equal(t, http.StatusNotFound, res.StatusCode)
}

func TestMcpUnauthorized(t *testing.T) {
	hub, user, _, server, _ := setupHub(t)
	hub.Settings().Meta.AppURL = "https://beszel.example.com/"
	expiredToken, err := user.Record.NewStaticAuthToken(time.Millisecond)
	require.NoError(t, err)
	time.Sleep(1100 * time.Millisecond) // token exp has second precision

	const settingsPage = "Settings > API Keys (https://beszel.example.com/settings/api-keys)"
	tests := []struct {
		name          string
		authorization string
		message       string
		challenge     string
	}{
		{
			name:      "missing",
			message:   `Missing API key. Create one in ` + settingsPage + ` and send it in the Authorization header as "Bearer <key>".`,
			challenge: `Bearer realm="beszel"`,
		},
		{
			name:          "invalid",
			authorization: "Bearer not-a-token",
			message:       `Invalid, expired or revoked API key. Create a new one in ` + settingsPage + ` and send it in the Authorization header as "Bearer <key>".`,
			challenge:     `Bearer realm="beszel", error="invalid_token", error_description="Invalid, expired or revoked API key. Create a new one in ` + settingsPage + ` and send it in the Authorization header as 'Bearer <key>'."`,
		},
		{
			name:          "expired",
			authorization: "Bearer " + expiredToken,
			message:       `Invalid, expired or revoked API key. Create a new one in ` + settingsPage + ` and send it in the Authorization header as "Bearer <key>".`,
			challenge:     `Bearer realm="beszel", error="invalid_token", error_description="Invalid, expired or revoked API key. Create a new one in ` + settingsPage + ` and send it in the Authorization header as 'Bearer <key>'."`,
		},
	}
	for _, tt := range tests {
		t.Run(tt.name, func(t *testing.T) {
			// every registered method is guarded, not only POST
			for _, method := range []string{http.MethodPost, http.MethodGet, http.MethodDelete} {
				req, err := http.NewRequest(method, server.URL+"/mcp",
					strings.NewReader(`{"jsonrpc":"2.0","id":1,"method":"initialize","params":{"protocolVersion":"2025-06-18","capabilities":{},"clientInfo":{"name":"test","version":"1"}}}`))
				require.NoError(t, err)
				req.Header.Set("Content-Type", "application/json")
				req.Header.Set("Accept", "application/json, text/event-stream")
				if tt.authorization != "" {
					req.Header.Set("Authorization", tt.authorization)
				}
				res, err := http.DefaultClient.Do(req)
				require.NoError(t, err)
				defer res.Body.Close()
				require.Equal(t, http.StatusUnauthorized, res.StatusCode, method)
				require.Equal(t, tt.challenge, res.Header.Get("WWW-Authenticate"), method)
				var body struct {
					Status  int    `json:"status"`
					Message string `json:"message"`
				}
				require.NoError(t, json.NewDecoder(res.Body).Decode(&body), method)
				require.Equal(t, http.StatusUnauthorized, body.Status, method)
				require.Equal(t, tt.message, body.Message, method)
			}
		})
	}
}

func TestMcpUnauthorizedWithoutAppURL(t *testing.T) {
	hub, _, _, server, _ := setupHub(t)
	hub.Settings().Meta.AppURL = ""
	res, err := http.Post(server.URL+"/mcp", "application/json", strings.NewReader("{}"))
	require.NoError(t, err)
	defer res.Body.Close()
	require.Equal(t, http.StatusUnauthorized, res.StatusCode)
	var body struct {
		Message string `json:"message"`
	}
	require.NoError(t, json.NewDecoder(res.Body).Decode(&body))
	require.Equal(t, `Missing API key. Create one in Settings > API Keys and send it in the Authorization header as "Bearer <key>".`, body.Message)
}

// TestMcpStaticApiKey verifies that API keys created on the settings page
// (static, non-refreshable user tokens) authenticate MCP requests.
func TestMcpStaticApiKey(t *testing.T) {
	_, user, _, server, _ := setupHub(t)
	apiKey, err := user.Record.NewStaticAuthToken(time.Hour)
	require.NoError(t, err)
	session := mcpClient(t, server.URL, "Bearer "+apiKey)
	result := callTool(t, session, "list_systems", nil)
	require.Len(t, result["systems"], 2)
}

// mcpInitialize sends a raw initialize request to the /mcp endpoint with the
// given Host header (empty keeps the server address).
func mcpInitialize(t *testing.T, serverURL string, token string, host string) *http.Response {
	t.Helper()
	req, err := http.NewRequest(http.MethodPost, serverURL+"/mcp",
		strings.NewReader(`{"jsonrpc":"2.0","id":1,"method":"initialize","params":{"protocolVersion":"2025-06-18","capabilities":{},"clientInfo":{"name":"test","version":"1"}}}`))
	require.NoError(t, err)
	req.Header.Set("Authorization", "Bearer "+token)
	req.Header.Set("Content-Type", "application/json")
	req.Header.Set("Accept", "application/json, text/event-stream")
	if host != "" {
		req.Host = host
	}
	res, err := http.DefaultClient.Do(req)
	require.NoError(t, err)
	t.Cleanup(func() { _ = res.Body.Close() })
	return res
}

func TestMcpReverseProxyHost(t *testing.T) {
	_, user, _, server, _ := setupHub(t)
	// a reverse proxy on the same host connects over loopback but forwards
	// the public Host header; this must not be rejected as DNS rebinding
	res := mcpInitialize(t, server.URL, user.Token, "beszel.example.com")
	require.Equal(t, http.StatusOK, res.StatusCode)
}

func TestMcpStateless(t *testing.T) {
	_, user, _, server, _ := setupHub(t)
	// no session is created, so idle sessions can't accumulate in memory
	res := mcpInitialize(t, server.URL, user.Token, "")
	require.Equal(t, http.StatusOK, res.StatusCode)
	require.Empty(t, res.Header.Get("Mcp-Session-Id"))
	// GET (standalone SSE stream) is answered by the MCP handler with 405
	// rather than falling through to the web UI
	req, err := http.NewRequest(http.MethodGet, server.URL+"/mcp", nil)
	require.NoError(t, err)
	req.Header.Set("Authorization", user.Token)
	req.Header.Set("Accept", "text/event-stream")
	getRes, err := http.DefaultClient.Do(req)
	require.NoError(t, err)
	defer getRes.Body.Close()
	require.Equal(t, http.StatusMethodNotAllowed, getRes.StatusCode)
}

func TestMcpListSystems(t *testing.T) {
	_, user, _, server, _ := setupHub(t)
	session := mcpClient(t, server.URL, user.Token)
	data := callTool(t, session, "list_systems", nil)
	systems := data["systems"].([]any)
	names := []string{}
	for _, system := range systems {
		names = append(names, system.(map[string]any)["name"].(string))
	}
	require.ElementsMatch(t, []string{"user-system-1", "user-system-2"}, names)
	first := systems[0].(map[string]any)
	require.Equal(t, float64(42), first["cpu_pct"])
	require.Equal(t, float64(51), first["memory_pct"])
	require.Equal(t, "up", first["status"])
	// legacy Info.Bandwidth (MB/s) is converted to bytes/sec
	require.Equal(t, float64(1572864), first["bandwidth_bps"])
	require.NotContains(t, data, "truncated")
}

func TestMcpGetSystem(t *testing.T) {
	_, user, _, server, userSystem := setupHub(t)
	session := mcpClient(t, server.URL, user.Token)
	data := callTool(t, session, "get_system", map[string]any{"system": "user-system-1"})
	require.Equal(t, "user-system-1", data["name"])
	serverInfo := data["server"].(map[string]any)
	require.Equal(t, "Test CPU 9000", serverInfo["cpu_model"])
	require.Equal(t, float64(8), serverInfo["cores"])
	require.Equal(t, "x86_64", serverInfo["arch"])
	require.Equal(t, float64(8589934592), serverInfo["memory_bytes"])

	// look up by id works
	data = callTool(t, session, "get_system", map[string]any{"system": userSystem.Id})
	require.Equal(t, "user-system-1", data["name"])

	// foreign system (by name or id) is not visible
	errText := callToolError(t, session, "get_system", map[string]any{"system": "other-system"})
	require.Contains(t, errText, "other-system")
	require.Contains(t, errText, "not found or not visible")
}

// TestMcpInodes checks that inode usage is exposed, and that missing inode data
// (older agents, unsupported filesystems) is omitted rather than read as zero.
func TestMcpInodes(t *testing.T) {
	hub, user, _, server, userSystem := setupHub(t)
	session := mcpClient(t, server.URL, user.Token)

	// nothing is reported before any record has inode data
	createStatsRecord(t, hub, userSystem.Id, map[string]any{"cpu": 10, "dp": 20}, 40)
	data := callTool(t, session, "get_system_stats", map[string]any{"system": "user-system-1", "hours": 1})
	require.NotContains(t, data["summary"], "avg_inodes_pct")
	require.NotContains(t, data["summary"], "max_inodes_pct")
	require.NotContains(t, callTool(t, session, "get_system", map[string]any{"system": "user-system-1"}), "inodes_pct")

	createStatsRecord(t, hub, userSystem.Id, map[string]any{"cpu": 10, "dp": 20, "it": 1000, "iu": 600}, 30)
	createStatsRecord(t, hub, userSystem.Id, map[string]any{"cpu": 10, "dp": 20, "it": 1000, "iu": 800,
		"efs": map[string]any{
			"data":  map[string]any{"d": 100, "du": 20, "it": 5000, "iu": 1234},
			"empty": map[string]any{"d": 100, "du": 0, "it": 5000},
			"boot":  map[string]any{"d": 1, "du": 0.1},
		}}, 10)
	userSystem.Set("info", map[string]any{"cpu": 42, "dp": 33, "ip": 80})
	require.NoError(t, hub.Save(userSystem))

	data = callTool(t, session, "get_system_stats", map[string]any{"system": "user-system-1", "hours": 1})
	samples := data["samples"].([]any)
	require.Len(t, samples, 3)
	require.NotContains(t, samples[0], "inodes_pct")
	require.Equal(t, float64(60), samples[1].(map[string]any)["inodes_pct"])
	summary := data["summary"].(map[string]any)
	require.Equal(t, float64(70), summary["avg_inodes_pct"])
	require.Equal(t, float64(80), summary["max_inodes_pct"])

	data = callTool(t, session, "get_system", map[string]any{"system": "user-system-1"})
	require.Equal(t, float64(80), data["inodes_pct"])
	filesystems := data["current"].(map[string]any)["filesystems"].(map[string]any)
	require.Equal(t, float64(5000), filesystems["data"].(map[string]any)["inodes_total"])
	require.Equal(t, float64(1234), filesystems["data"].(map[string]any)["inodes_used"])
	require.Equal(t, float64(0), filesystems["empty"].(map[string]any)["inodes_used"])
	require.NotContains(t, filesystems["boot"], "inodes_total")
	require.NotContains(t, filesystems["boot"], "inodes_used")
}

func TestMcpSwapPercentage(t *testing.T) {
	hub, user, _, server, userSystem := setupHub(t)
	session := mcpClient(t, server.URL, user.Token)
	params := map[string]any{"system": "user-system-1", "hours": 1}
	createStatsRecord(t, hub, userSystem.Id, map[string]any{"mp": 10}, 30)
	data := callTool(t, session, "get_system_stats", params)
	require.NotContains(t, data["summary"], "avg_swap_pct")
	require.NotContains(t, data["summary"], "max_swap_pct")

	createStatsRecord(t, hub, userSystem.Id, map[string]any{"swap": []uint64{1000, 500}}, 20)
	// records from agents before 0.21.1 only have the deprecated GB fields
	createStatsRecord(t, hub, userSystem.Id, map[string]any{"s": 4, "su": 0}, 10)
	data = callTool(t, session, "get_system_stats", params)
	samples := data["samples"].([]any)
	require.Len(t, samples, 3)
	require.NotContains(t, samples[0], "swap_pct")
	require.Equal(t, float64(0), samples[2].(map[string]any)["swap_pct"])
	summary := data["summary"].(map[string]any)
	require.Equal(t, float64(25), summary["avg_swap_pct"])
	require.Equal(t, float64(50), summary["max_swap_pct"])

	userSystem.Set("info", map[string]any{"sp": 0})
	require.NoError(t, hub.Save(userSystem))
	current := callTool(t, session, "get_system", map[string]any{"system": "user-system-1"})
	require.Equal(t, float64(0), current["swap_pct"])
}

func TestMcpGetSystemStats(t *testing.T) {
	hub, user, _, server, userSystem := setupHub(t)
	session := mcpClient(t, server.URL, user.Token)
	// modern (bytes/s, with per-core usage), legacy network (MB/s) and legacy
	// disk (MB/s) formats
	createStatsRecord(t, hub, userSystem.Id, map[string]any{"cpu": 80, "mp": 40, "dp": 20, "b": [2]uint64{1000, 2000}, "cpus": []uint16{70, 90},
		"nie": map[string][4]uint64{"eth0": {1, 2, 3, 4}, "eth1": {10, 0, 0, 20}}}, 30)
	createStatsRecord(t, hub, userSystem.Id, map[string]any{"cpu": 40, "mp": 60, "dp": 40, "ns": 1, "nr": 2}, 20)
	createStatsRecord(t, hub, userSystem.Id, map[string]any{"cpu": 10, "mp": 10, "dp": 10, "dr": 2, "dw": 1}, 10)

	// a 1 hour lookback defaults to the 1m resolution
	data := callTool(t, session, "get_system_stats", map[string]any{"system": "user-system-1", "hours": 1})
	require.Equal(t, "1m", data["period"])
	samples := data["samples"].([]any)
	require.Len(t, samples, 3)
	require.Equal(t, float64(1000), samples[0].(map[string]any)["net_sent_bps"])
	require.Equal(t, float64(1048576), samples[1].(map[string]any)["net_sent_bps"])
	// errors and discards are totals over all interfaces and directions
	require.Equal(t, float64(13), samples[0].(map[string]any)["net_errors"])
	require.Equal(t, float64(27), samples[0].(map[string]any)["net_discards"])
	require.NotContains(t, samples[1], "net_errors")
	require.NotContains(t, samples[1], "net_discards")
	// legacy disk MB/s fields are converted to bytes/sec
	require.Equal(t, float64(2097152), samples[2].(map[string]any)["disk_read_bps"])
	require.Equal(t, float64(1048576), samples[2].(map[string]any)["disk_write_bps"])
	summary := data["summary"].(map[string]any)
	require.InDelta(t, 43.3333, summary["avg_cpu_pct"], 0.001)
	require.Equal(t, float64(80), summary["max_cpu_pct"])
	require.InDelta(t, 36.6667, summary["avg_memory_pct"], 0.001)
	// summary applies the same legacy conversions (sent, recv order)
	maxBandwidth := summary["max_bandwidth_bps"].([]any)
	require.Equal(t, float64(1048576), maxBandwidth[0])
	require.Equal(t, float64(2097152), maxBandwidth[1])
	maxDiskIO := summary["max_disk_io_bps"].([]any)
	require.Equal(t, float64(2097152), maxDiskIO[0])
	require.Equal(t, float64(1048576), maxDiskIO[1])

	// invalid period
	errText := callToolError(t, session, "get_system_stats", map[string]any{"system": "user-system-1", "period": "5s"})
	require.Contains(t, errText, "invalid period")
}

// createContainer adds a containers record (the current state of one
// container, as written by the hub on each agent update).
func createContainer(t *testing.T, hub *beszelTests.TestHub, id string, systemId string, fields map[string]any) {
	t.Helper()
	data := map[string]any{"id": id, "system": systemId, "updated": time.Now().UTC().UnixMilli()}
	for key, value := range fields {
		data[key] = value
	}
	_, err := beszelTests.CreateRecord(hub, "containers", data)
	require.NoError(t, err)
}

func TestMcpListContainers(t *testing.T) {
	hub, user, other, server, userSystem := setupHub(t)
	userSystem2 := findSystemByName(t, hub, "user-system-2")
	otherSystem := findSystemByName(t, hub, "other-system")
	createContainer(t, hub, "aaaaaa000001", userSystem.Id, map[string]any{
		"name": "web", "image": "nginx:1.27", "status": "Up 3 hours", "health": 2,
		"cpu": 12.5, "memory": 256, "net": 2000, "updatable": true, "diskIo": true, "diskWrite": 5000,
	})
	createContainer(t, hub, "aaaaaa000002", userSystem2.Id, map[string]any{
		"name": "postgres", "image": "postgres:17", "status": "Up 2 days", "health": 3, "cpu": 3, "memory": 1024,
	})
	createContainer(t, hub, "aaaaaa000003", userSystem2.Id, map[string]any{"name": "cache", "cpu": 40, "memory": 64})
	// not visible to user
	createContainer(t, hub, "aaaaaa000004", otherSystem.Id, map[string]any{"name": "secret", "memory": 4096})
	session := mcpClient(t, server.URL, user.Token)

	// across all visible systems, sorted by memory by default
	data := callTool(t, session, "list_containers", nil)
	require.NotContains(t, data, "system")
	require.Equal(t, float64(3), data["count"])
	containers := data["containers"].([]any)
	require.Len(t, containers, 3)
	top := containers[0].(map[string]any)
	require.Equal(t, "postgres", top["name"])
	require.Equal(t, "user-system-2", top["system"])
	require.Equal(t, "unhealthy", top["health"])
	require.Equal(t, float64(1024), top["mem_mb"])
	require.Equal(t, "web", containers[1].(map[string]any)["name"])
	require.Equal(t, "cache", containers[2].(map[string]any)["name"])

	// limit reports truncation
	data = callTool(t, session, "list_containers", map[string]any{"sort": "cpu", "limit": 1})
	require.Equal(t, true, data["truncated"])
	containers = data["containers"].([]any)
	require.Len(t, containers, 1)
	require.Equal(t, "cache", containers[0].(map[string]any)["name"])
	data = callTool(t, session, "list_containers", map[string]any{"sort": "disk_write", "limit": 1})
	require.Equal(t, "web", data["containers"].([]any)[0].(map[string]any)["name"])

	// filters
	data = callTool(t, session, "list_containers", map[string]any{"health": "unhealthy"})
	require.Equal(t, float64(1), data["count"])
	data = callTool(t, session, "list_containers", map[string]any{"name": "post"})
	require.Equal(t, float64(1), data["count"])

	// one system: reported once at the top level
	data = callTool(t, session, "list_containers", map[string]any{"system": "user-system-1"})
	require.Equal(t, "user-system-1", data["system"])
	containers = data["containers"].([]any)
	require.Len(t, containers, 1)
	web := containers[0].(map[string]any)
	require.NotContains(t, web, "system")
	require.Equal(t, "nginx:1.27", web["image"])
	require.Equal(t, "Up 3 hours", web["status"])
	require.Equal(t, "healthy", web["health"])
	require.Equal(t, float64(12.5), web["cpu_pct"])
	require.Equal(t, float64(2000), web["net_bps"])
	// zero is a reading, and disk I/O is only left out when it isn't reported
	require.Equal(t, float64(0), web["disk_read_bps"])
	require.Equal(t, float64(5000), web["disk_write_bps"])
	require.NotContains(t, top, "disk_read_bps")
	require.NotContains(t, top, "disk_write_bps")
	require.Equal(t, true, web["update_available"])

	// invalid params
	require.Contains(t, callToolError(t, session, "list_containers", map[string]any{"sort": "size"}), "invalid sort")
	require.Contains(t, callToolError(t, session, "list_containers", map[string]any{"health": "sick"}), "invalid health")
	require.Contains(t, callToolError(t, session, "list_containers", map[string]any{"system": "other-system"}), "not found or not visible")

	// the other user only sees their own container
	otherSession := mcpClient(t, server.URL, other.Token)
	data = callTool(t, otherSession, "list_containers", nil)
	require.Equal(t, float64(1), data["count"])
	require.Equal(t, "secret", data["containers"].([]any)[0].(map[string]any)["name"])
}

func TestMcpListContainersShareAll(t *testing.T) {
	hub, user, _, server, _ := setupHubWithShareAll(t, "true")
	createContainer(t, hub, "bbbbbb000001", findSystemByName(t, hub, "other-system").Id, map[string]any{"name": "shared", "memory": 10})
	session := mcpClient(t, server.URL, user.Token)
	data := callTool(t, session, "list_containers", nil)
	require.Equal(t, float64(1), data["count"])
	require.Equal(t, "other-system", data["containers"].([]any)[0].(map[string]any)["system"])
}

func TestMcpListContainersState(t *testing.T) {
	hub, user, _, server, userSystem := setupHub(t)
	// docker status text -> expected state, using the hub's rules for stopped
	// and crashed containers
	statuses := []struct {
		status string
		state  string
	}{
		{"", "running"}, // older agents send running containers without a status
		{"Up 2 hours", "running"},
		{"Up 3 days (healthy)", "running"},
		{"Up 2 days (Paused)", "stopped"},
		{"Created", "stopped"},
		{"Exited (0) 2 hours ago", "stopped"},
		{"Exited (143) 2 hours ago", "stopped"}, // SIGTERM from docker stop
		{"Exited (137) 2 hours ago", "crashed"}, // SIGKILL, usually OOM
		{"Exited (1) 5 minutes ago", "crashed"},
		{"Restarting (1) 5 seconds ago", "crashed"},
		{"Dead", "crashed"},
	}
	expected := map[string][]string{}
	for i, s := range statuses {
		name := fmt.Sprintf("c%02d", i)
		createContainer(t, hub, fmt.Sprintf("cccccc0000%02d", i), userSystem.Id, map[string]any{"name": name, "status": s.status})
		expected[s.state] = append(expected[s.state], name)
	}
	session := mcpClient(t, server.URL, user.Token)

	// every container reports its state
	data := callTool(t, session, "list_containers", map[string]any{"sort": "name"})
	containers := data["containers"].([]any)
	require.Len(t, containers, len(statuses))
	for i, c := range containers {
		require.Equal(t, statuses[i].state, c.(map[string]any)["state"], "status %q", statuses[i].status)
	}

	// the state filter selects exactly the containers that report that state
	for _, state := range []string{"running", "stopped", "crashed"} {
		data := callTool(t, session, "list_containers", map[string]any{"sort": "name", "state": state})
		var names []string
		for _, c := range data["containers"].([]any) {
			names = append(names, c.(map[string]any)["name"].(string))
		}
		require.Equal(t, expected[state], names, "state %s", state)
	}

	require.Contains(t, callToolError(t, session, "list_containers", map[string]any{"state": "paused"}), "invalid state")
}

func TestMcpListAlerts(t *testing.T) {
	hub, user, _, server, userSystem := setupHub(t)
	session := mcpClient(t, server.URL, user.Token)
	_, err := beszelTests.CreateRecord(hub, "alerts", map[string]any{
		"name": "CPU", "user": user.Record.Id, "system": userSystem.Id, "value": 90,
	})
	require.NoError(t, err)

	// regular user sees only their own alerts
	data := callTool(t, session, "list_alerts", nil)
	alerts := data["alerts"].([]any)
	require.Len(t, alerts, 1)
	alert := alerts[0].(map[string]any)
	require.Equal(t, "CPU", alert["name"])
	require.Equal(t, float64(90), alert["value"])
	// unset JSON state is omitted, not rendered as the literal string "null"
	require.NotContains(t, alert, "state")
	// system names are resolved at the list level
	require.Equal(t, map[string]any{userSystem.Id: "user-system-1"}, data["systems"])

	// superuser sees all alerts
	superuser, err := beszelTests.CreateSuperuser(hub, "mcp-superuser@example.com", "password")
	require.NoError(t, err)
	superToken, err := superuser.NewAuthToken()
	require.NoError(t, err)
	superSession := mcpClient(t, server.URL, superToken)
	data = callTool(t, superSession, "list_alerts", nil)
	alerts = data["alerts"].([]any)
	require.Len(t, alerts, 1)
}

func TestMcpListAlertsStructuredState(t *testing.T) {
	hub, user, _, server, userSystem := setupHub(t)
	_, err := beszelTests.CreateRecord(hub, "alerts", map[string]any{
		"name": "NetworkMonitorLoss", "user": user.Record.Id, "system": userSystem.Id, "value": 10,
		"state": map[string]any{"monitors": map[string]string{"monitor-1": "down"}},
	})
	require.NoError(t, err)
	session := mcpClient(t, server.URL, user.Token)
	data := callTool(t, session, "list_alerts", nil)
	alerts := data["alerts"].([]any)
	require.Len(t, alerts, 1)
	// state is passed through as a JSON object rather than an encoded string
	require.Equal(t, map[string]any{"monitors": map[string]any{"monitor-1": "down"}},
		alerts[0].(map[string]any)["state"])
}

func TestMcpToolsList(t *testing.T) {
	_, user, _, server, _ := setupHub(t)
	session := mcpClient(t, server.URL, user.Token)
	listResult, err := session.ListTools(context.Background(), nil)
	require.NoError(t, err)
	names := make([]string, 0, len(listResult.Tools))
	for _, tool := range listResult.Tools {
		names = append(names, tool.Name)
	}
	require.ElementsMatch(t, []string{
		"list_systems", "get_system", "get_system_stats", "get_container_stats", "list_containers", "list_alerts",
		"list_alert_events", "list_services", "get_disk_health", "list_network_monitors",
	}, names)
}

func TestMcpShareAllSystems(t *testing.T) {
	_, user, _, server, _ := setupHubWithShareAll(t, "true")
	session := mcpClient(t, server.URL, user.Token)
	data := callTool(t, session, "list_systems", nil)
	require.Equal(t, float64(3), data["count"])
	// another user's system is readable when SHARE_ALL_SYSTEMS is enabled
	data = callTool(t, session, "get_system", map[string]any{"system": "other-system"})
	require.Equal(t, "other-system", data["name"])
}

func TestMcpAmbiguousSystemName(t *testing.T) {
	hub, user, _, server, _ := setupHub(t)
	// a second system with the same name owned by the same user
	createSystem(t, hub, "user-system-1", user.Record.Id)
	session := mcpClient(t, server.URL, user.Token)
	errText := callToolError(t, session, "get_system", map[string]any{"system": "user-system-1"})
	require.Contains(t, errText, "ambiguous")
}

func TestMcpBearerPrefix(t *testing.T) {
	_, user, _, server, _ := setupHub(t)
	// the Bearer prefix, as sent by most real MCP clients, is accepted
	session := mcpClient(t, server.URL, "Bearer "+user.Token)
	data := callTool(t, session, "list_systems", nil)
	require.Equal(t, float64(2), data["count"])
}

func TestMcpStatsHoursClamp(t *testing.T) {
	_, user, _, server, _ := setupHub(t)
	session := mcpClient(t, server.URL, user.Token)
	data := callTool(t, session, "get_system_stats", map[string]any{"system": "user-system-1", "hours": 1000})
	// lookback is clamped to 720 hours (480m retention)
	require.Equal(t, "480m", data["period"])
	from, err := time.Parse(time.RFC3339, data["from"].(string))
	require.NoError(t, err)
	require.WithinDuration(t, from, time.Now().UTC().Add(-720*time.Hour), 5*time.Minute)
}

func TestMcpStatsDefaultPeriod(t *testing.T) {
	_, user, _, server, _ := setupHub(t)
	session := mcpClient(t, server.URL, user.Token)
	// without a period, the finest resolution covering the lookback is used
	for _, tc := range []struct {
		hours  any
		period string
	}{
		{nil, "20m"}, // default 24 hours
		{0.5, "1m"},
		{1, "1m"},
		{2, "10m"},
		{12, "10m"},
		{24, "20m"},
		{48, "120m"},
		{168, "120m"},
		{169, "480m"},
		{720, "480m"},
	} {
		args := map[string]any{"system": "user-system-1"}
		if tc.hours != nil {
			args["hours"] = tc.hours
		}
		data := callTool(t, session, "get_system_stats", args)
		require.Equal(t, tc.period, data["period"], "hours=%v", tc.hours)
		// no records: samples is an empty array, not null
		require.Equal(t, []any{}, data["samples"], "hours=%v", tc.hours)
	}
}

func TestMcpStatsExplicitPeriodRetention(t *testing.T) {
	hub, user, _, server, userSystem := setupHub(t)
	session := mcpClient(t, server.URL, user.Token)
	createStatsRecord(t, hub, userSystem.Id, map[string]any{"cpu": 50}, 10)
	// an explicit period is honored, but the reported range is shortened to
	// its retention instead of claiming to cover the requested hours
	data := callTool(t, session, "get_system_stats", map[string]any{"system": "user-system-1", "period": "1m", "hours": 24})
	require.Equal(t, "1m", data["period"])
	require.Len(t, data["samples"].([]any), 1)
	require.Contains(t, data["note"], "only kept for 1 hour,")
	from, err := time.Parse(time.RFC3339, data["from"].(string))
	require.NoError(t, err)
	require.WithinDuration(t, from, time.Now().UTC().Add(-time.Hour), 5*time.Minute)
}

func TestMcpStatsUntil(t *testing.T) {
	hub, user, _, server, userSystem := setupHub(t)
	session := mcpClient(t, server.URL, user.Token)
	// a spike 12 hours ago and recent normal usage, at 20m resolution
	createHistoryRecord(t, hub, "system_stats", userSystem.Id, "20m", map[string]any{"cpu": 95}, 12*60)
	createHistoryRecord(t, hub, "system_stats", userSystem.Id, "20m", map[string]any{"cpu": 10}, 60)
	now := time.Now().UTC()

	// a 2 hour window ending 11 hours ago reaches back 13 hours, so 20m
	// records are used and only the spike is in range
	until := now.Add(-11 * time.Hour)
	data := callTool(t, session, "get_system_stats", map[string]any{
		"system": "user-system-1", "hours": 2, "until": until.Format(time.RFC3339),
	})
	require.Equal(t, "20m", data["period"])
	require.NotContains(t, data, "note")
	require.Equal(t, until.Format(time.RFC3339), data["to"])
	require.Equal(t, until.Add(-2*time.Hour).Format(time.RFC3339), data["from"])
	samples := data["samples"].([]any)
	require.Len(t, samples, 1)
	require.Equal(t, float64(95), samples[0].(map[string]any)["cpu_pct"])

	// until in the future is capped to now
	data = callTool(t, session, "get_system_stats", map[string]any{
		"system": "user-system-1", "until": now.Add(time.Hour).Format(time.RFC3339),
	})
	to, err := time.Parse(time.RFC3339, data["to"].(string))
	require.NoError(t, err)
	require.WithinDuration(t, now, to, time.Minute)
	require.Len(t, data["samples"].([]any), 2)

	// a range older than any retention holds no data
	data = callTool(t, session, "get_system_stats", map[string]any{
		"system": "user-system-1", "until": now.Add(-40 * 24 * time.Hour).Format(time.RFC3339),
	})
	require.Equal(t, "480m", data["period"])
	require.Contains(t, data["note"], "so this range holds no data")
	require.Equal(t, []any{}, data["samples"])

	// a range partly older than the auto-selected period's retention is shortened
	data = callTool(t, session, "get_system_stats", map[string]any{
		"system": "user-system-1", "hours": 720, "until": now.Add(-24 * time.Hour).Format(time.RFC3339),
	})
	require.Equal(t, "480m", data["period"])
	require.Contains(t, data["note"], "records are only kept for 30 days, so the range was shortened")

	errText := callToolError(t, session, "get_system_stats", map[string]any{"system": "user-system-1", "until": "yesterday"})
	require.Contains(t, errText, "invalid until")
}

func TestMcpStatsSummaryUsesStoredPeaks(t *testing.T) {
	hub, user, _, server, userSystem := setupHub(t)
	session := mcpClient(t, server.URL, user.Token)
	// rollup records hold window averages plus the peaks within each window:
	// one minute at 100% CPU inside an otherwise idle 20 minutes
	const gib = 1024 * 1024 * 1024
	createHistoryRecord(t, hub, "system_stats", userSystem.Id, "20m", map[string]any{
		"cpu": 9.75, "cpum": 100,
		"mp": 40, "mem": [4]uint64{16 * gib, 6 * gib, 0, 0}, "memm": 15 * gib,
		"b": [2]uint64{1000, 2000}, "bm": [2]uint64{50000, 60000},
		"dio": [2]uint64{300, 400}, "diom": [2]uint64{70000, 80000},
	}, 120)
	createHistoryRecord(t, hub, "system_stats", userSystem.Id, "20m", map[string]any{
		"cpu": 5, "cpum": 7, "mp": 50, "mem": [4]uint64{16 * gib, 8 * gib, 0, 0},
		"b": [2]uint64{1500, 1000}, "dio": [2]uint64{500, 100},
	}, 60)
	// rollup created by an older hub with deprecated MB/s network and GB memory fields
	createHistoryRecord(t, hub, "system_stats", userSystem.Id, "20m", map[string]any{
		"cpu": 6, "ns": 0.01, "nr": 0.02, "nsm": 0.5, "nrm": 0.01,
		"mp": 30, "m": 8, "mu": 2.4, "mm": 7,
	}, 40)

	// the default 24 hour range uses 20m records
	data := callTool(t, session, "get_system_stats", map[string]any{"system": "user-system-1"})
	require.Equal(t, "20m", data["period"])
	summary := data["summary"].(map[string]any)
	// peaks come from the stored maxima, not the highest window average
	require.Equal(t, float64(100), summary["max_cpu_pct"])
	require.Equal(t, 93.75, summary["max_memory_pct"])
	require.Equal(t, []any{float64(524288), float64(60000)}, summary["max_bandwidth_bps"])
	require.Equal(t, []any{float64(70000), float64(80000)}, summary["max_disk_io_bps"])
	// averages are unchanged
	require.InDelta(t, 6.9167, summary["avg_cpu_pct"], 0.001)
	require.InDelta(t, 40, summary["avg_memory_pct"], 0.001)
	// samples still report the window averages
	samples := data["samples"].([]any)
	require.Len(t, samples, 3)
	require.Equal(t, 9.75, samples[0].(map[string]any)["cpu_pct"])
	require.Equal(t, float64(40), samples[0].(map[string]any)["memory_pct"])
	// each peak carries the time of the record holding it
	times := make([]any, len(samples))
	for i, sample := range samples {
		times[i] = sample.(map[string]any)["time"]
	}
	require.Equal(t, times[0], summary["max_cpu_time"])
	require.Equal(t, times[0], summary["max_memory_time"])
	require.Equal(t, []any{times[2], times[0]}, summary["max_bandwidth_time"])
	require.Equal(t, []any{times[0], times[0]}, summary["max_disk_io_time"])

	// the peak of older records comes from the deprecated GB fields
	data = callTool(t, session, "get_system_stats", map[string]any{"system": "user-system-1", "period": "20m", "hours": 1})
	summary = data["summary"].(map[string]any)
	require.Equal(t, float64(1), summary["count"])
	require.Equal(t, 87.5, summary["max_memory_pct"])
}

func TestMcpContainerStats(t *testing.T) {
	hub, user, _, server, userSystem := setupHub(t)
	session := mcpClient(t, server.URL, user.Token)
	createHistoryRecord(t, hub, "container_stats", userSystem.Id, "1m", []map[string]any{
		{"n": "web", "c": 10, "m": 100, "b": [2]uint64{100, 200}, "d": [2]uint64{0, 1000}},
		{"n": "db", "c": 5, "m": 500},
	}, 30)
	createHistoryRecord(t, hub, "container_stats", userSystem.Id, "1m", []map[string]any{
		{"n": "web", "c": 90, "m": 120, "d": [2]uint64{0, 4000}},
		// deprecated MB/s network fields of older agents
		{"n": "db", "c": 20, "m": 800, "ns": 1},
	}, 20)
	createHistoryRecord(t, hub, "container_stats", userSystem.Id, "1m", []map[string]any{
		{"n": "web", "c": 15, "m": 110},
	}, 10)
	now := time.Now().UTC()

	// summaries sorted by peak CPU, without samples
	data := callTool(t, session, "get_container_stats", map[string]any{"system": "user-system-1", "hours": 1})
	require.Equal(t, "user-system-1", data["system"])
	require.Equal(t, "1m", data["period"])
	require.Equal(t, float64(2), data["count"])
	containers := data["containers"].([]any)
	require.Len(t, containers, 2)
	web := containers[0].(map[string]any)
	require.Equal(t, "web", web["name"])
	require.Equal(t, float64(3), web["sample_count"])
	require.InDelta(t, 38.3333, web["avg_cpu_pct"], 0.001)
	require.Equal(t, float64(90), web["max_cpu_pct"])
	maxCpuTime, err := time.Parse(time.RFC3339, web["max_cpu_time"].(string))
	require.NoError(t, err)
	require.WithinDuration(t, now.Add(-20*time.Minute), maxCpuTime, time.Minute)
	require.Equal(t, float64(300), web["max_net_bps"])
	// averaged over the two records with disk I/O data
	require.Equal(t, []any{float64(0), float64(2500)}, web["avg_disk_io_bps"])
	require.Equal(t, []any{float64(0), float64(4000)}, web["max_disk_io_bps"])
	require.Equal(t, []any{"", web["max_cpu_time"]}, web["max_disk_io_time"])
	require.NotContains(t, web, "samples")
	db := containers[1].(map[string]any)
	require.Equal(t, "db", db["name"])
	require.Equal(t, float64(2), db["sample_count"])
	require.Equal(t, float64(650), db["avg_mem_mb"])
	require.Equal(t, float64(800), db["max_mem_mb"])
	require.Equal(t, float64(1048576), db["max_net_bps"])
	require.NotContains(t, db, "avg_disk_io_bps")
	require.NotContains(t, db, "max_disk_io_bps")

	// sort by peak memory, limited
	data = callTool(t, session, "get_container_stats", map[string]any{"system": "user-system-1", "hours": 1, "sort": "memory", "limit": 1})
	require.Equal(t, true, data["truncated"])
	containers = data["containers"].([]any)
	require.Len(t, containers, 1)
	require.Equal(t, "db", containers[0].(map[string]any)["name"])

	// containers without disk I/O data come last
	data = callTool(t, session, "get_container_stats", map[string]any{"system": "user-system-1", "hours": 1, "sort": "disk_read"})
	require.Equal(t, "web", data["containers"].([]any)[0].(map[string]any)["name"])

	// a container filter (case-insensitive substring) includes its samples
	data = callTool(t, session, "get_container_stats", map[string]any{"system": "user-system-1", "hours": 1, "container": "WE"})
	containers = data["containers"].([]any)
	require.Len(t, containers, 1)
	samples := containers[0].(map[string]any)["samples"].([]any)
	require.Len(t, samples, 3)
	require.Equal(t, float64(90), samples[1].(map[string]any)["cpu_pct"])
	require.Equal(t, []any{float64(0), float64(4000)}, samples[1].(map[string]any)["disk_io_bps"])
	require.NotContains(t, samples[2], "disk_io_bps")
	data = callTool(t, session, "get_container_stats", map[string]any{"system": "user-system-1", "hours": 1, "container": "nope"})
	require.Equal(t, []any{}, data["containers"])
	require.Contains(t, data["note"], `no containers matching "nope"`)

	// until limits the range to the first two records
	data = callTool(t, session, "get_container_stats", map[string]any{
		"system": "user-system-1", "period": "1m", "hours": 1, "until": now.Add(-15 * time.Minute).Format(time.RFC3339),
	})
	web = data["containers"].([]any)[0].(map[string]any)
	require.Equal(t, float64(2), web["sample_count"])
	require.Equal(t, float64(90), web["max_cpu_pct"])

	// no records
	data = callTool(t, session, "get_container_stats", map[string]any{"system": "user-system-2"})
	require.Equal(t, []any{}, data["containers"])
	require.Contains(t, data["note"], "no 20m container records")

	require.Contains(t, callToolError(t, session, "get_container_stats", map[string]any{"system": "other-system"}), "not found or not visible")
	require.Contains(t, callToolError(t, session, "get_container_stats", map[string]any{"system": "user-system-1", "sort": "name"}), "invalid sort")
}

func TestMcpTruncatedSystems(t *testing.T) {
	hub, user, _, server, _ := setupHub(t)
	// fill beyond the 200 record cap
	for i := range 201 {
		_, err := beszelTests.CreateRecord(hub, "systems", map[string]any{
			"name":  fmt.Sprintf("bulk-system-%03d", i),
			"host":  "127.0.0.1",
			"users": []string{user.Record.Id},
		})
		require.NoError(t, err)
	}
	session := mcpClient(t, server.URL, user.Token)
	data := callTool(t, session, "list_systems", nil)
	// the 200 record cap is reached and flagged
	require.Equal(t, float64(200), data["count"])
	require.Equal(t, true, data["truncated"])
}

func TestMcpGetSystemUpdatesAndCurrent(t *testing.T) {
	hub, user, _, server, userSystem := setupHub(t)
	// pending package updates ("pu": [total, security, phased]), battery ("bat":
	// [percent, charge state]) and connected Wi-Fi ("wf") come from system info
	reloadSystem := hubFindSystem(t, hub, userSystem.Id)
	reloadSystem.Set("info", map[string]any{
		"cpu": 42,
		"dt":  61.5,
		"pu":  [3]uint16{12, 2, 3}, // [total, security, phased]
		"bat": [2]int{80, 3},       // plain ints: json/v2 encodes [2]uint8 as base64
		"wf": map[string]any{
			"wlan0": map[string]any{"s": "home", "r": -52},
			"wlan1": map[string]any{"s": "guest"}, // associated, no RSSI
			"ap0":   map[string]any{"s": "router", "r": -40, "a": true},
		},
	})
	require.NoError(t, hub.Save(reloadSystem))
	session := mcpClient(t, server.URL, user.Token)
	data := callTool(t, session, "get_system", map[string]any{"system": "user-system-1"})
	require.Equal(t, map[string]any{"total": float64(12), "security": float64(2), "phased": float64(3)}, data["updates"])
	require.Equal(t, map[string]any{"percent": float64(80), "state": "charging"}, data["battery"])
	wifi := map[string]any{
		"wlan0": map[string]any{"ssid": "home", "signal_dbm": float64(-52)},
		"wlan1": map[string]any{"ssid": "guest"},
		"ap0":   map[string]any{"ssid": "router", "signal_dbm": float64(-40), "access_point": true},
	}
	require.Equal(t, wifi, data["wifi"])
	// list_systems carries the same summary fields
	list := callTool(t, session, "list_systems", nil)
	for _, entry := range list["systems"].([]any) {
		if entry.(map[string]any)["name"] == "user-system-1" {
			require.Equal(t, wifi, entry.(map[string]any)["wifi"])
			require.Equal(t, 61.5, entry.(map[string]any)["temp_c"])
			require.Equal(t, map[string]any{"percent": float64(80), "state": "charging"}, entry.(map[string]any)["battery"])
		}
	}

	// detailed current metrics come from the latest 1m system_stats record
	createStatsRecord(t, hub, userSystem.Id, map[string]any{
		"cpu":  55,
		"t":    map[string]float64{"cpu": 45.5, "nvme": 38},
		"g":    map[string]any{"nvidia0": map[string]any{"n": "RTX", "u": 30, "mu": 1024, "mt": 8192}},
		"swap": [2]uint64{1073741824, 536870912},
		"tcp":  [3]uint32{120, 35, 190},
		"swio": [2]uint64{4096, 0},
		"f":    map[string]uint16{"fan1": 1200},
		"efs": map[string]any{
			"mnt/data": map[string]any{"d": 100, "du": 20, "rb": 4096, "wb": 2048},
			"flash":    map[string]any{"disk": [2]uint64{2 << 20, 768 << 10}, "d": 0, "du": 0},
		},
		"bat": [2]uint8{80, 1},
		// per-core usage sent by current agents (a byte slice that json/v2
		// rejects unless it unmarshals numeric arrays itself)
		"cpus": []uint16{50, 60},
	}, 1)
	data = callTool(t, session, "get_system", map[string]any{"system": "user-system-1"})
	current := data["current"].(map[string]any)
	require.Equal(t, map[string]any{"cpu": float64(45.5), "nvme": float64(38)}, current["temperatures"])
	gpus := current["gpus"].(map[string]any)["nvidia0"].(map[string]any)
	require.Equal(t, float64(30), gpus["u"])
	require.Equal(t, []any{float64(1073741824), float64(536870912)}, current["swap_bytes"])
	require.Equal(t, []any{float64(4096), float64(0)}, current["swap_io_bps"])
	require.Equal(t, map[string]any{"fan1": float64(1200)}, current["fans"])
	require.Equal(t, map[string]any{"established": float64(120), "time_wait": float64(35), "total": float64(190)}, current["tcp_connections"])
	filesystems := current["filesystems"].(map[string]any)
	legacy := filesystems["mnt/data"].(map[string]any)
	require.Equal(t, float64(4096), legacy["read_bps"])
	require.Equal(t, float64(2048), legacy["write_bps"])
	require.Equal(t, float64(100), legacy["total_gb"])
	require.Equal(t, float64(20), legacy["used_gb"])
	flash := filesystems["flash"].(map[string]any)
	require.Equal(t, 2.0/1024, flash["total_gb"])
	require.Equal(t, 0.75/1024, flash["used_gb"])
	// battery is reported once, in the summary
	require.NotContains(t, current, "battery")
}

func TestMcpLastSeen(t *testing.T) {
	hub, user, _, server, userSystem := setupHub(t)
	session := mcpClient(t, server.URL, user.Token)
	// the agent has never connected
	data := callTool(t, session, "get_system", map[string]any{"system": "user-system-1"})
	require.NotContains(t, data, "last_seen")

	record := hubFindSystem(t, hub, userSystem.Id)
	record.Set("info", map[string]any{"ls": 1_700_000_000})
	require.NoError(t, hub.Save(record))
	data = callTool(t, session, "get_system", map[string]any{"system": "user-system-1"})
	require.Equal(t, "2023-11-14T22:13:20Z", data["last_seen"], "not the time of the last edit")
}

// hubFindSystem reloads a system record for updates (create hooks reset fields).
// findSystemByName returns the system record with the given (unique) name.
func findSystemByName(t *testing.T, hub *beszelTests.TestHub, name string) *core.Record {
	t.Helper()
	system, err := hub.FindFirstRecordByData("systems", "name", name)
	require.NoError(t, err)
	return system
}

func hubFindSystem(t *testing.T, hub *beszelTests.TestHub, systemId string) *core.Record {
	t.Helper()
	system, err := hub.FindRecordById("systems", systemId)
	require.NoError(t, err)
	return system
}

func TestMcpListServices(t *testing.T) {
	hub, user, _, server, userSystem := setupHub(t)
	_, err := beszelTests.CreateRecord(hub, "systemd_services", map[string]any{
		"system": userSystem.Id, "name": "nginx.service", "state": 2, "sub": 3,
		"cpu": 12.5, "cpuPeak": 30, "memory": 456789, "memPeak": 500000,
		"updated": time.Now().UTC().UnixMilli(),
	})
	require.NoError(t, err)
	_, err = beszelTests.CreateRecord(hub, "systemd_services", map[string]any{
		"system": findSystemByName(t, hub, "user-system-2").Id, "name": "backup.timer", "state": 0, "sub": 5,
		"cpu": 0.5, "memory": 900000,
	})
	require.NoError(t, err)
	_, err = beszelTests.CreateRecord(hub, "systemd_services", map[string]any{
		"system": findSystemByName(t, hub, "other-system").Id, "name": "cron.service", "state": 2,
	})
	require.NoError(t, err)
	session := mcpClient(t, server.URL, user.Token)

	// one system
	data := callTool(t, session, "list_services", map[string]any{"system": "user-system-1"})
	require.Equal(t, "user-system-1", data["system"])
	services := data["services"].([]any)
	require.Len(t, services, 1)
	service := services[0].(map[string]any)
	require.Equal(t, "nginx.service", service["name"])
	require.NotContains(t, service, "system")
	require.Equal(t, "failed", service["state"])
	require.Equal(t, float64(30), service["cpu_peak_pct"])
	require.Equal(t, float64(456789), service["mem_bytes"])

	// failed services across all visible systems (not the other user's)
	data = callTool(t, session, "list_services", map[string]any{"state": "failed"})
	services = data["services"].([]any)
	require.Len(t, services, 1)
	require.Equal(t, "user-system-1", services[0].(map[string]any)["system"])

	// sorted by memory across systems
	data = callTool(t, session, "list_services", map[string]any{"sort": "memory"})
	services = data["services"].([]any)
	require.Len(t, services, 2)
	require.Equal(t, "backup.timer", services[0].(map[string]any)["name"])
	require.Equal(t, "waiting", services[0].(map[string]any)["sub"])
	require.Equal(t, "user-system-2", services[0].(map[string]any)["system"])

	require.Contains(t, callToolError(t, session, "list_services", map[string]any{"state": "broken"}), "invalid state")
}

func TestMcpDiskHealth(t *testing.T) {
	hub, user, _, server, userSystem := setupHub(t)
	userSystem2 := findSystemByName(t, hub, "user-system-2")
	_, err := beszelTests.CreateRecord(hub, "smart_devices", map[string]any{
		"system": userSystem.Id, "name": "nvme0n1", "model": "Samsung 990 Pro", "state": "PASSED",
		"type": "ssd", "serial": "S6ZNF0", "firmware": "2B2QGXA7", "capacity": 1024110208,
		"temp": 45, "hours": 12345, "cycles": 100,
	})
	require.NoError(t, err)
	_, err = beszelTests.CreateRecord(hub, "smart_devices", map[string]any{
		"system": userSystem2.Id, "name": "sda", "state": "FAILED",
	})
	require.NoError(t, err)
	_, err = beszelTests.CreateRecord(hub, "smart_devices", map[string]any{
		"system": findSystemByName(t, hub, "other-system").Id, "name": "sdb", "state": "FAILED",
	})
	require.NoError(t, err)
	_, err = beszelTests.CreateRecord(hub, "zfs_pools", map[string]any{
		"system": userSystem.Id, "name": "tank", "display_name": "Tank", "health": "ONLINE",
		"size": 4096, "alloc": 1024, "free": 3072, "updated": time.Now().UTC(),
	})
	require.NoError(t, err)
	_, err = beszelTests.CreateRecord(hub, "zfs_pools", map[string]any{
		"system": userSystem2.Id, "name": "backup", "health": "DEGRADED", "updated": time.Now().UTC(),
	})
	require.NoError(t, err)
	session := mcpClient(t, server.URL, user.Token)

	// one system
	data := callTool(t, session, "get_disk_health", map[string]any{"system": "user-system-1"})
	require.Equal(t, "user-system-1", data["system"])
	smart := data["smart_devices"].([]any)
	require.Len(t, smart, 1)
	device := smart[0].(map[string]any)
	require.Equal(t, "nvme0n1", device["name"])
	require.Equal(t, "PASSED", device["state"])
	require.Equal(t, float64(45), device["temp_c"])
	require.Equal(t, float64(12345), device["power_on_hours"])
	pools := data["zfs_pools"].([]any)
	require.Len(t, pools, 1)
	pool := pools[0].(map[string]any)
	require.Equal(t, "tank", pool["name"])
	require.Equal(t, "ONLINE", pool["health"])
	require.Equal(t, float64(1024), pool["alloc_bytes"])

	// all visible systems
	data = callTool(t, session, "get_disk_health", nil)
	require.Len(t, data["smart_devices"].([]any), 2)
	require.Len(t, data["zfs_pools"].([]any), 2)

	// only problems, across all visible systems
	data = callTool(t, session, "get_disk_health", map[string]any{"problems_only": true})
	smart = data["smart_devices"].([]any)
	require.Len(t, smart, 1)
	require.Equal(t, "sda", smart[0].(map[string]any)["name"])
	require.Equal(t, "user-system-2", smart[0].(map[string]any)["system"])
	pools = data["zfs_pools"].([]any)
	require.Len(t, pools, 1)
	require.Equal(t, "backup", pools[0].(map[string]any)["name"])
	require.Equal(t, "user-system-2", pools[0].(map[string]any)["system"])
}

func TestMcpNetworkMonitors(t *testing.T) {
	hub, user, _, server, userSystem := setupHub(t)
	_, err := beszelTests.CreateRecord(hub, "network_monitors", map[string]any{
		"system": userSystem.Id, "name": "DNS resolver", "target": "1.1.1.1", "protocol": "icmp", "interval": 60,
		// response times are stored in microseconds
		"enabled": true, "res": 12500, "resAvg1h": 11000, "resMin1h": 9000, "resMax1h": 40250, "loss1h": 0.5,
	})
	require.NoError(t, err)
	_, err = beszelTests.CreateRecord(hub, "network_monitors", map[string]any{
		"system": findSystemByName(t, hub, "user-system-2").Id, "target": "example.com", "protocol": "icmp",
		"interval": 60, "enabled": true, "res": 80000, "loss1h": 12,
	})
	require.NoError(t, err)
	session := mcpClient(t, server.URL, user.Token)

	// one system
	data := callTool(t, session, "list_network_monitors", map[string]any{"system": "user-system-1"})
	require.Equal(t, "user-system-1", data["system"])
	monitors := data["monitors"].([]any)
	require.Len(t, monitors, 1)
	monitor := monitors[0].(map[string]any)
	require.Equal(t, "1.1.1.1", monitor["target"])
	require.Equal(t, "DNS resolver", monitor["name"])
	require.NotContains(t, monitor, "system")
	require.Equal(t, "icmp", monitor["protocol"])
	require.Equal(t, true, monitor["enabled"])
	require.Equal(t, float64(12.5), monitor["latency_ms"])
	require.Equal(t, float64(11), monitor["latency_avg_1h_ms"])
	require.Equal(t, float64(40.25), monitor["latency_max_1h_ms"])
	require.Equal(t, float64(0.5), monitor["loss_pct_1h"])
	require.NotContains(t, data, "truncated")

	// worst packet loss across all visible systems
	data = callTool(t, session, "list_network_monitors", map[string]any{"sort": "loss"})
	monitors = data["monitors"].([]any)
	require.Len(t, monitors, 2)
	require.Equal(t, "example.com", monitors[0].(map[string]any)["target"])
	require.NotContains(t, monitors[0].(map[string]any), "name")
	require.Equal(t, "user-system-2", monitors[0].(map[string]any)["system"])
	require.Equal(t, float64(80), monitors[0].(map[string]any)["latency_ms"])
}

func TestMcpTruncatedNetworkMonitors(t *testing.T) {
	hub, user, _, server, userSystem := setupHub(t)
	// fill beyond the 200 record cap
	for i := range 201 {
		_, err := beszelTests.CreateRecord(hub, "network_monitors", map[string]any{
			"system": userSystem.Id, "target": fmt.Sprintf("10.0.%d.%d", i/256, i%256),
			"protocol": "icmp", "interval": 60, "enabled": true,
		})
		require.NoError(t, err)
	}
	session := mcpClient(t, server.URL, user.Token)
	data := callTool(t, session, "list_network_monitors", map[string]any{"system": "user-system-1"})
	require.Equal(t, float64(200), data["count"])
	require.Equal(t, true, data["truncated"])
}

func TestMcpListAlertEvents(t *testing.T) {
	hub, user, other, server, userSystem := setupHub(t)
	_, err := beszelTests.CreateRecord(hub, "alerts_history", map[string]any{
		"user": user.Record.Id, "system": userSystem.Id, "alert_id": "alert-1",
		"name": "CPU", "value": 95.5,
	})
	require.NoError(t, err)
	_, err = beszelTests.CreateRecord(hub, "alerts_history", map[string]any{
		"user": other.Record.Id, "system": getSystemIdByName(t, hub, "other-system"), "alert_id": "alert-2",
		"name": "Memory", "value": 91,
	})
	require.NoError(t, err)
	session := mcpClient(t, server.URL, user.Token)
	data := callTool(t, session, "list_alert_events", nil)
	// regular user sees only their own alert events
	events := data["events"].([]any)
	require.Len(t, events, 1)
	event := events[0].(map[string]any)
	require.Equal(t, "CPU", event["name"])
	require.Equal(t, float64(95.5), event["value"])
	// resolved_at stays unset while the event is ongoing
	require.NotContains(t, event, "resolved_at")
	// system names resolved at the list level
	require.Equal(t, map[string]any{userSystem.Id: "user-system-1"}, data["systems"])

	// superuser sees all events
	superuser, err := beszelTests.CreateSuperuser(hub, "mcp-events-super@example.com", "password")
	require.NoError(t, err)
	superToken, err := superuser.NewAuthToken()
	require.NoError(t, err)
	superSession := mcpClient(t, server.URL, superToken)
	data = callTool(t, superSession, "list_alert_events", nil)
	require.Len(t, data["events"].([]any), 2)
}

// For system alerts the history value is the configured threshold (copied
// from the alert record), so the output schema must say so; otherwise a model
// reads an 80% CPU threshold as the measured CPU usage.
func TestMcpListAlertEventsValueSchemaDescribesThreshold(t *testing.T) {
	_, user, _, server, _ := setupHub(t)
	session := mcpClient(t, server.URL, user.Token)
	listResult, err := session.ListTools(context.Background(), nil)
	require.NoError(t, err)
	var outputSchema any
	for _, tool := range listResult.Tools {
		if tool.Name == "list_alert_events" {
			outputSchema = tool.OutputSchema
		}
	}
	require.NotNil(t, outputSchema)
	raw, err := json.Marshal(outputSchema)
	require.NoError(t, err)
	var schema struct {
		Properties struct {
			Events struct {
				Items struct {
					Properties map[string]struct {
						Description string `json:"description"`
					} `json:"properties"`
				} `json:"items"`
			} `json:"events"`
		} `json:"properties"`
	}
	require.NoError(t, json.Unmarshal(raw, &schema))
	value, ok := schema.Properties.Events.Items.Properties["value"]
	require.True(t, ok, "events[].value should be in the output schema")
	require.Contains(t, value.Description, "threshold")
	require.Contains(t, value.Description, "not the measured value")
}

// getSystemIdByName returns a system's id by exact name.
func getSystemIdByName(t *testing.T, hub *beszelTests.TestHub, name string) string {
	t.Helper()
	system, err := hub.FindFirstRecordByFilter("systems", "name = {:name}", dbx.Params{"name": name})
	require.NoError(t, err)
	return system.Id
}

func TestMcpStatsUndecodableRecords(t *testing.T) {
	hub, user, _, server, userSystem := setupHub(t)
	session := mcpClient(t, server.URL, user.Token)
	createStatsRecord(t, hub, userSystem.Id, map[string]any{"cpu": 20}, 20)
	// valid JSON that doesn't match the stats struct is skipped with a note
	// instead of silently shrinking the result
	createStatsRecord(t, hub, userSystem.Id, map[string]any{"cpu": "not a number"}, 10)
	data := callTool(t, session, "get_system_stats", map[string]any{"system": "user-system-1", "hours": 1})
	require.Len(t, data["samples"].([]any), 1)
	require.Contains(t, data["note"], "1 of 2 records could not be decoded")
}

func TestMcpSystemTags(t *testing.T) {
	hub, user, _, server, _ := setupHub(t)
	tagged := createSystem(t, hub, "tagged-system", user.Record.Id)
	tagged.Set("tags", []string{"Prod", "eu"})
	tagged.Set("info", map[string]any{"sp": 0})
	require.NoError(t, hub.Save(tagged))
	// another user's system with the same tag
	other, err := hub.FindFirstRecordByData("systems", "name", "other-system")
	require.NoError(t, err)
	other.Set("tags", []string{"prod"})
	require.NoError(t, hub.Save(other))
	session := mcpClient(t, server.URL, user.Token)

	// tags are listed, and filtering by tag ignores case and skips systems the user can't see
	data := callTool(t, session, "list_systems", map[string]any{"tag": "prod"})
	require.Equal(t, float64(1), data["count"])
	system := data["systems"].([]any)[0].(map[string]any)
	require.Equal(t, "tagged-system", system["name"])
	require.Equal(t, []any{"Prod", "eu"}, system["tags"])
	require.Equal(t, float64(0), system["swap_pct"])

	data = callTool(t, session, "list_systems", map[string]any{"tag": "missing"})
	require.Equal(t, float64(0), data["count"])

	// get_system includes tags
	data = callTool(t, session, "get_system", map[string]any{"system": "tagged-system"})
	require.Equal(t, []any{"Prod", "eu"}, data["tags"])
}
