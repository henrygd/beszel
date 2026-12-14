//go:build testing

package hub

import (
	"bytes"
	"encoding/json"
	"net/http"
	"net/http/httptest"
	"testing"

	"ganigeorgiev.com/pocketbase/pocketbase/apis"
	"ganigeorgiev.com/pocketbase/pocketbase/core"
	"github.com/henrygd/beszel/internal/entities/monitor"
	"github.com/stretchr/testify/assert"
	"github.com/stretchr/testify/require"
)

func TestCreateNetworkMonitorsOnPausedSystem(t *testing.T) {
	for _, batch := range []bool{false, true} {
		name := "single"
		if batch {
			name = "batch"
		}
		t.Run(name, func(t *testing.T) {
			hub, testApp, err := createTestHub(t)
			require.NoError(t, err)
			defer cleanupTestHub(hub, testApp)
			bindNetworkMonitorsEvents(hub)

			user, err := createTestUser(hub)
			require.NoError(t, err)
			system, err := createTestRecord(hub, "systems", map[string]any{
				"name": "Paused", "host": "localhost", "port": "45876",
				"status": "paused", "users": []string{user.Id},
			})
			require.NoError(t, err)
			// Paused systems are not loaded into the manager at startup.
			_, err = hub.sm.GetSystem(system.Id)
			require.Error(t, err)

			payload := func(target string) map[string]any {
				return map[string]any{
					"system": system.Id, "target": target, "protocol": "icmp",
					"interval": 60, "enabled": true,
				}
			}
			url := "/api/collections/network_monitors/records"
			var body any = payload("1.1.1.1")
			count := 1
			if batch {
				body = map[string]any{"requests": []map[string]any{
					{"method": "POST", "url": url, "body": payload("1.1.1.1")},
					{"method": "POST", "url": url, "body": payload("8.8.8.8")},
				}}
				url = "/api/batch"
				count = 2
			}
			data, err := json.Marshal(body)
			require.NoError(t, err)
			token, err := user.NewAuthToken()
			require.NoError(t, err)
			router, err := apis.NewRouter(hub)
			require.NoError(t, err)
			handler, err := router.BuildMux()
			require.NoError(t, err)
			request := httptest.NewRequest(http.MethodPost, url, bytes.NewReader(data))
			request.Header.Set("Content-Type", "application/json")
			request.Header.Set("Authorization", token)
			response := httptest.NewRecorder()
			handler.ServeHTTP(response, request)
			assert.Equal(t, http.StatusOK, response.Code, response.Body.String())

			records, err := hub.FindAllRecords("network_monitors")
			require.NoError(t, err)
			require.Len(t, records, count)
			for _, record := range records {
				assert.Equal(t, system.Id, record.GetString("system"))
				assert.True(t, record.GetBool("enabled"))
			}
		})
	}
}

func TestGenerateMonitorID(t *testing.T) {
	tests := []struct {
		name     string
		systemID string
		config   monitor.Config
		expected string
	}{
		{
			name:     "Short hash meets the record ID minimum",
			systemID: "000000000012369",
			config:   monitor.Config{Protocol: "icmp", Target: "gateway.example.com"},
			expected: "0b3fd2",
		},
		{
			name:     "Existing six-character ID is unchanged",
			systemID: "000000000000274",
			config:   monitor.Config{Protocol: "icmp", Target: "gateway.example.com"},
			expected: "77a996",
		},
		{
			name:     "HTTP monitor on example.com",
			systemID: "sys123",
			config: monitor.Config{
				Protocol: "http",
				Target:   "example.com",
				Port:     0,
				Interval: 60,
			},
			expected: "a20a5827",
		},
		{
			name:     "HTTP monitor on example.com with different port",
			systemID: "sys123",
			config: monitor.Config{
				Protocol: "http",
				Target:   "example.com",
				Port:     8080,
				Interval: 60,
			},
			expected: "a20a5827",
		},
		{
			name:     "HTTP monitor on example.com with different system ID",
			systemID: "sys1234",
			config: monitor.Config{
				Protocol: "http",
				Target:   "example.com",
				Port:     80,
				Interval: 60,
			},
			expected: "ab602ae7",
		},
		{
			name:     "Same monitor, different interval",
			systemID: "sys1234",
			config: monitor.Config{
				Protocol: "http",
				Target:   "example.com",
				Port:     80,
				Interval: 120,
			},
			expected: "ab602ae7",
		},
		{
			name:     "ICMP monitor on 1.1.1.1",
			systemID: "sys456",
			config: monitor.Config{
				Protocol: "icmp",
				Target:   "1.1.1.1",
				Port:     0,
				Interval: 10,
			},
			expected: "6d13a4a4",
		}, {
			name:     "ICMP monitor on 1.1.1.1 with different system ID",
			systemID: "sys4567",
			config: monitor.Config{
				Protocol: "icmp",
				Target:   "1.1.1.1",
				Port:     0,
				Interval: 10,
			},
			expected: "ddd6c81",
		},
		{
			name:     "TCP monitor on example.com with port 443",
			systemID: "sys789",
			config: monitor.Config{
				Protocol: "tcp",
				Target:   "example.com",
				Port:     443,
				Interval: 30,
			},
			expected: "677b991",
		},
		{
			name:     "TCP monitor on example.com with port 8443",
			systemID: "sys789",
			config: monitor.Config{
				Protocol: "tcp",
				Target:   "example.com",
				Port:     8443,
				Interval: 30,
			},
			expected: "84167969",
		},
		{
			name:     "DNS monitor on example.com with server 1.1.1.1",
			systemID: "sys999",
			config: monitor.Config{
				Protocol: "dns",
				Target:   "example.com",
				Server:   "1.1.1.1",
				Interval: 30,
			},
			expected: "2175898b",
		},
		{
			name:     "DNS monitor on example.com with different server",
			systemID: "sys999",
			config: monitor.Config{
				Protocol: "dns",
				Target:   "example.com",
				Server:   "8.8.8.8",
				Interval: 30,
			},
			expected: "ebcd8b33",
		},
		{
			name:     "DNS monitor on example.com with no server (system resolver)",
			systemID: "sys999",
			config: monitor.Config{
				Protocol: "dns",
				Target:   "example.com",
				Server:   "",
				Interval: 30,
			},
			expected: "19476a7",
		},
	}

	for _, tt := range tests {
		t.Run(tt.name, func(t *testing.T) {
			got := generateMonitorID(tt.systemID, tt.config)
			assert.Equal(t, tt.expected, got, "generateMonitorID() = %v, want %v", got, tt.expected)
		})
	}
}

func TestGenerateMonitorIDIPVersion(t *testing.T) {
	config := monitor.Config{Protocol: "http", Target: "https://example.com"}
	auto := generateMonitorID("sys123", config)
	config.IPVersion = monitor.IPVersion4
	v4 := generateMonitorID("sys123", config)
	config.IPVersion = monitor.IPVersion6
	v6 := generateMonitorID("sys123", config)

	assert.NotEqual(t, auto, v4)
	assert.NotEqual(t, auto, v6)
	assert.NotEqual(t, v4, v6)
}

func TestNetworkMonitorRejectsInvalidIPVersion(t *testing.T) {
	hub, testApp, err := createTestHub(t)
	require.NoError(t, err)
	defer cleanupTestHub(hub, testApp)
	bindNetworkMonitorsEvents(hub)
	user, err := createTestUser(hub)
	require.NoError(t, err)
	system, err := createTestRecord(hub, "systems", map[string]any{
		"name": "Paused", "host": "localhost", "port": "45876", "status": "paused", "users": []string{user.Id},
	})
	require.NoError(t, err)

	for _, ipVersion := range []int{4, 6} {
		_, err = createTestRecord(hub, "network_monitors", map[string]any{
			"system": system.Id, "target": "example.com", "protocol": "icmp", "interval": 60, "ipVersion": ipVersion,
		})
		require.NoError(t, err, "IP version %d", ipVersion)
	}
	for _, ipVersion := range []int{5, 260, -1} {
		_, err = createTestRecord(hub, "network_monitors", map[string]any{
			"system": system.Id, "target": "example.com", "protocol": "icmp", "interval": 60, "ipVersion": ipVersion,
		})
		require.ErrorContains(t, err, "invalid IP version", "IP version %d", ipVersion)
	}
}

func TestNetworkMonitorShortIDRequests(t *testing.T) {
	for _, method := range []string{http.MethodPost, http.MethodPatch} {
		t.Run(method, func(t *testing.T) {
			hub, testApp, err := createTestHub(t)
			require.NoError(t, err)
			defer cleanupTestHub(hub, testApp)
			bindNetworkMonitorsEvents(hub)
			user, err := createTestUser(hub)
			require.NoError(t, err)
			system, err := createTestRecord(hub, "systems", map[string]any{
				"id": "000000000012369", "name": "Paused", "host": "localhost", "port": "45876",
				"status": "paused", "users": []string{user.Id},
			})
			require.NoError(t, err)
			payload := map[string]any{
				"system": system.Id, "target": "gateway.example.com", "protocol": "icmp",
				"interval": 60, "enabled": true,
			}
			url := "/api/collections/network_monitors/records"
			var oldID string
			if method == http.MethodPatch {
				previous, err := createTestRecord(hub, "network_monitors", map[string]any{
					"system": system.Id, "target": "website.example.com", "protocol": "icmp", "interval": 60,
				})
				require.NoError(t, err)
				oldID = previous.Id
				url += "/" + oldID
			}
			data, err := json.Marshal(payload)
			require.NoError(t, err)
			token, err := user.NewAuthToken()
			require.NoError(t, err)
			router, err := apis.NewRouter(hub)
			require.NoError(t, err)
			handler, err := router.BuildMux()
			require.NoError(t, err)
			request := httptest.NewRequest(method, url, bytes.NewReader(data))
			request.Header.Set("Content-Type", "application/json")
			request.Header.Set("Authorization", token)
			response := httptest.NewRecorder()
			handler.ServeHTTP(response, request)
			require.Equal(t, http.StatusOK, response.Code, response.Body.String())
			record, err := hub.FindRecordById("network_monitors", "0b3fd2")
			require.NoError(t, err)
			assert.Equal(t, "gateway.example.com", record.GetString("target"))
			if oldID != "" {
				_, err = hub.FindRecordById("network_monitors", oldID)
				require.Error(t, err)
			}
		})
	}
}

func TestNetworkMonitorNameEditsPreserveHistory(t *testing.T) {
	hub, testApp, err := createTestHub(t)
	require.NoError(t, err)
	defer cleanupTestHub(hub, testApp)
	user, err := createTestUser(hub)
	require.NoError(t, err)
	system, err := createTestRecord(hub, "systems", map[string]any{
		"name": "Example", "host": "localhost", "port": "45876", "status": "paused", "users": []string{user.Id},
	})
	require.NoError(t, err)
	// A display-only edit should also work for imported monitors with an existing ID.
	record, err := createTestRecord(hub, "network_monitors", map[string]any{
		"id": "imported01", "system": system.Id, "target": "http://LOCALHOST:80/health",
		"protocol": "http", "interval": 60, "enabled": true,
	})
	require.NoError(t, err)
	sample, err := createTestRecord(hub, "network_monitor_stats", map[string]any{
		"system": system.Id, "monitor": record.Id, "type": "1m", "created": 1234567890000, "total_count": 1,
	})
	require.NoError(t, err)
	bindNetworkMonitorsEvents(hub)
	token, err := user.NewAuthToken()
	require.NoError(t, err)
	router, err := apis.NewRouter(hub)
	require.NoError(t, err)
	handler, err := router.BuildMux()
	require.NoError(t, err)
	for _, name := range []string{"Health check", "API health", ""} {
		data, err := json.Marshal(map[string]string{"name": name})
		require.NoError(t, err)
		req := httptest.NewRequest(http.MethodPatch, "/api/collections/network_monitors/records/"+record.Id, bytes.NewReader(data))
		req.Header.Set("Content-Type", "application/json")
		req.Header.Set("Authorization", token)
		res := httptest.NewRecorder()
		handler.ServeHTTP(res, req)
		require.Equal(t, http.StatusOK, res.Code, res.Body.String())
		saved, err := hub.FindRecordById("network_monitors", record.Id)
		require.NoError(t, err)
		assert.Equal(t, name, saved.GetString("name"))
		assert.Equal(t, record.GetString("target"), saved.GetString("target"))
	}
	savedSample, err := hub.FindRecordById("network_monitor_stats", sample.Id)
	require.NoError(t, err)
	assert.Equal(t, record.Id, savedSample.GetString("monitor"))
}

func TestNetworkMonitorNameUniquePerSystem(t *testing.T) {
	hub, testApp, err := createTestHub(t)
	require.NoError(t, err)
	defer cleanupTestHub(hub, testApp)
	bindNetworkMonitorsEvents(hub)
	user, err := createTestUser(hub)
	require.NoError(t, err)
	var systems []*core.Record
	for _, id := range []string{"000000000000001", "000000000000002"} {
		system, err := createTestRecord(hub, "systems", map[string]any{
			"id": id, "name": id, "host": "localhost", "port": "45876", "status": "paused", "users": []string{user.Id},
		})
		require.NoError(t, err)
		systems = append(systems, system)
	}
	create := func(system *core.Record, name, target string) (*core.Record, error) {
		return createTestRecord(hub, "network_monitors", map[string]any{
			"system": system.Id, "name": name, "target": target, "protocol": "icmp", "interval": 60,
		})
	}

	gateway, err := create(systems[0], "Gateway", "gateway.example.com")
	require.NoError(t, err)
	// The same target on another system can share the name.
	_, err = create(systems[1], "Gateway", "gateway.example.com")
	require.NoError(t, err)
	// Unnamed monitors don't conflict.
	_, err = create(systems[0], "", "one.example.com")
	require.NoError(t, err)
	_, err = create(systems[0], "", "two.example.com")
	require.NoError(t, err)
	_, err = create(systems[0], "Gateway", "other.example.com")
	require.Error(t, err)

	// Changing the target gives the monitor a new ID, which must keep its name.
	data, err := json.Marshal(map[string]any{"target": "router.example.com"})
	require.NoError(t, err)
	token, err := user.NewAuthToken()
	require.NoError(t, err)
	router, err := apis.NewRouter(hub)
	require.NoError(t, err)
	handler, err := router.BuildMux()
	require.NoError(t, err)
	request := httptest.NewRequest(http.MethodPatch, "/api/collections/network_monitors/records/"+gateway.Id, bytes.NewReader(data))
	request.Header.Set("Content-Type", "application/json")
	request.Header.Set("Authorization", token)
	response := httptest.NewRecorder()
	handler.ServeHTTP(response, request)
	require.Equal(t, http.StatusOK, response.Code, response.Body.String())
	record, err := hub.FindFirstRecordByFilter("network_monitors", "system = {:system} && name = 'Gateway'", map[string]any{"system": systems[0].Id})
	require.NoError(t, err)
	assert.NotEqual(t, gateway.Id, record.Id)
	assert.Equal(t, "router.example.com", record.GetString("target"))
}

func TestCopyMonitorToNewRecordDropsResultFields(t *testing.T) {
	hub, testApp, err := createTestHub(t)
	require.NoError(t, err)
	defer cleanupTestHub(hub, testApp)

	collection, err := hub.FindCachedCollectionByNameOrId("network_monitors")
	require.NoError(t, err)
	oldRecord := core.NewRecord(collection)
	oldRecord.Load(map[string]any{
		"system":        "sys123",
		"name":          "Example",
		"target":        "https://example.com",
		"protocol":      "http",
		"port":          443,
		"server":        "1.1.1.1",
		"interval":      60,
		"enabled":       true,
		"skipTlsVerify": true,
		"ipVersion":     6,
		"statusCodes":   "200-299,401",
		"res":           1200,
		"resAvg1h":      1300,
		"resMin1h":      900,
		"resMax1h":      1600,
		"loss1h":        5,
		"certInfo":      map[string]any{"expires": 1800000000000},
		"updated":       "2026-04-29 12:00:00.000Z",
	})

	newRecord := copyMonitorToNewRecord(oldRecord, "next12345")

	assert.Equal(t, "next12345", newRecord.Id)
	assert.Equal(t, "Example", newRecord.GetString("name"))
	assert.Equal(t, "https://example.com", newRecord.GetString("target"))
	assert.Equal(t, "http", newRecord.GetString("protocol"))
	assert.Equal(t, 443, newRecord.GetInt("port"))
	assert.Equal(t, "1.1.1.1", newRecord.GetString("server"))
	assert.True(t, newRecord.GetBool("enabled"))
	assert.True(t, newRecord.GetBool("skipTlsVerify"))
	assert.Equal(t, 6, newRecord.GetInt("ipVersion"))
	assert.Equal(t, "200-299,401", newRecord.GetString("statusCodes"))
	assert.Contains(t, []string{"", "null"}, newRecord.GetString("certInfo"))
	assert.Zero(t, newRecord.GetFloat("res"))
	assert.Zero(t, newRecord.GetFloat("resAvg1h"))
	assert.Zero(t, newRecord.GetFloat("resMin1h"))
	assert.Zero(t, newRecord.GetFloat("resMax1h"))
	assert.Zero(t, newRecord.GetFloat("loss1h"))
	assert.Equal(t, "", newRecord.GetString("updated"))
}

func TestUpdateNetworkMonitorSystemAuthorization(t *testing.T) {
	hub, testApp, err := createTestHub(t)
	require.NoError(t, err)
	defer cleanupTestHub(hub, testApp)
	require.NoError(t, setCollectionAuthSettings(hub))
	bindNetworkMonitorsEvents(hub)

	alice, err := createTestUser(hub)
	require.NoError(t, err)
	bob, err := createTestRecord(hub, "users", map[string]any{
		"email":    "bob@example.com",
		"password": "password123",
	})
	require.NoError(t, err)

	aliceSystemA, err := createTestRecord(hub, "systems", map[string]any{
		"name": "AliceSystemA", "host": "localhost", "port": "45876",
		"status": "paused", "users": []string{alice.Id},
	})
	require.NoError(t, err)
	aliceSystemC, err := createTestRecord(hub, "systems", map[string]any{
		"name": "AliceSystemC", "host": "localhost", "port": "45877",
		"status": "paused", "users": []string{alice.Id},
	})
	require.NoError(t, err)
	bobSystemB, err := createTestRecord(hub, "systems", map[string]any{
		"name": "BobSystemB", "host": "localhost", "port": "45878",
		"status": "paused", "users": []string{bob.Id},
	})
	require.NoError(t, err)

	monitorRecord, err := createTestRecord(hub, "network_monitors", map[string]any{
		"system": aliceSystemA.Id, "target": "1.1.1.1", "protocol": "icmp",
		"interval": 60, "enabled": true,
	})
	require.NoError(t, err)

	aliceToken, err := alice.NewAuthToken()
	require.NoError(t, err)
	router, err := apis.NewRouter(hub)
	require.NoError(t, err)
	handler, err := router.BuildMux()
	require.NoError(t, err)

	// 1. Alice cannot move her monitor to Bob's system B
	patchBobBody, err := json.Marshal(map[string]any{
		"system":   bobSystemB.Id,
		"target":   "http://127.0.0.1:12345/probe",
		"protocol": "http",
		"interval": 60,
		"enabled":  true,
	})
	require.NoError(t, err)
	req := httptest.NewRequest(http.MethodPatch, "/api/collections/network_monitors/records/"+monitorRecord.Id, bytes.NewReader(patchBobBody))
	req.Header.Set("Content-Type", "application/json")
	req.Header.Set("Authorization", aliceToken)
	resp := httptest.NewRecorder()
	handler.ServeHTTP(resp, req)
	assert.Equal(t, http.StatusForbidden, resp.Code, resp.Body.String())

	records, err := hub.FindAllRecords("network_monitors")
	require.NoError(t, err)
	require.Len(t, records, 1)
	assert.Equal(t, monitorRecord.Id, records[0].Id)
	assert.Equal(t, aliceSystemA.Id, records[0].GetString("system"))

	// 2. Alice can move her monitor to her own system C
	patchAliceBody, err := json.Marshal(map[string]any{
		"system":   aliceSystemC.Id,
		"target":   "1.1.1.1",
		"protocol": "icmp",
		"interval": 60,
		"enabled":  true,
	})
	require.NoError(t, err)
	req2 := httptest.NewRequest(http.MethodPatch, "/api/collections/network_monitors/records/"+monitorRecord.Id, bytes.NewReader(patchAliceBody))
	req2.Header.Set("Content-Type", "application/json")
	req2.Header.Set("Authorization", aliceToken)
	resp2 := httptest.NewRecorder()
	handler.ServeHTTP(resp2, req2)
	assert.Equal(t, http.StatusOK, resp2.Code, resp2.Body.String())

	records, err = hub.FindAllRecords("network_monitors")
	require.NoError(t, err)
	require.Len(t, records, 1)
	assert.Equal(t, aliceSystemC.Id, records[0].GetString("system"))
}

func TestNetworkMonitorStatusCodesValidation(t *testing.T) {
	hub, testApp, err := createTestHub(t)
	require.NoError(t, err)
	defer cleanupTestHub(hub, testApp)
	bindNetworkMonitorsEvents(hub)

	user, err := createTestUser(hub)
	require.NoError(t, err)
	system, err := createTestRecord(hub, "systems", map[string]any{
		"name": "Status codes", "host": "localhost", "port": "45876",
		"status": "paused", "users": []string{user.Id},
	})
	require.NoError(t, err)
	collection, err := hub.FindCachedCollectionByNameOrId("network_monitors")
	require.NoError(t, err)

	tests := map[string]bool{
		"":             true,
		"200":          true,
		"200-299":      true,
		"200-299,401":  true,
		"100-599":      true,
		"200, 401":     false,
		"200-":         false,
		"600":          false,
		"20":           false,
		"ok":           false,
		"200-299,":     false,
		"200-299;401":  false,
		"200-299-401":  false,
		"200,401,abcd": false,
		"299-200":      false,
		"200,401-400":  false,
		"200-200":      true,
	}
	for statusCodes, valid := range tests {
		record := core.NewRecord(collection)
		record.Load(map[string]any{
			"system": system.Id, "target": "https://example.com/" + statusCodes, "protocol": "http",
			"interval": 60, "statusCodes": statusCodes,
		})
		err := hub.Save(record)
		if valid {
			assert.NoError(t, err, "status codes %q", statusCodes)
		} else {
			assert.Error(t, err, "status codes %q", statusCodes)
		}
	}
}
