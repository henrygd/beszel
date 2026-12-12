//go:build testing

package hub_test

import (
	"encoding/json"
	"io"
	"net"
	"net/http"
	"net/http/httptest"
	"sync/atomic"
	"testing"

	"github.com/fxamacker/cbor/v2"
	"github.com/gliderlabs/ssh"
	"github.com/henrygd/beszel/internal/common"
	"github.com/henrygd/beszel/internal/entities/proxmox"
	"github.com/henrygd/beszel/internal/hub/systems"
	beszelTests "github.com/henrygd/beszel/internal/tests"
	"github.com/stretchr/testify/require"
)

func TestProxmoxGuestEndpoint(t *testing.T) {
	t.Setenv("SHARE_ALL_SYSTEMS", "false")
	t.Setenv("BESZEL_HUB_SHARE_ALL_SYSTEMS", "false")
	hub, handler := firstUserTestMux(t)
	t.Cleanup(hub.Cleanup)
	owner, err := beszelTests.CreateUserWithRole(hub, "owner@example.com", "password123", "user")
	require.NoError(t, err)
	other, err := beszelTests.CreateUserWithRole(hub, "other@example.com", "password123", "user")
	require.NoError(t, err)
	ownerToken, err := owner.NewAuthToken()
	require.NoError(t, err)
	otherToken, err := other.NewAuthToken()
	require.NoError(t, err)

	var requests atomic.Int32
	agent := &ssh.Server{Version: "beszel_0.22.0", Handler: func(s ssh.Session) {
		var request common.HubRequest[common.ProxmoxGuestDetailsRequest]
		if err := cbor.NewDecoder(s).Decode(&request); err != nil {
			t.Error(err)
			return
		}
		if request.Action == common.GetProxmoxGuestDetails && request.Data.VMID == 102 {
			requests.Add(1)
			// "connection" must not be mistaken for an SSH connection error and retried
			if err := cbor.NewEncoder(s).Encode(common.AgentResponse{Error: "proxmox api: 595 connection refused"}); err != nil {
				t.Error(err)
			}
			return
		}
		if request.Action != common.GetProxmoxGuestDetails || request.Data.VMID != 100 {
			t.Errorf("unexpected agent request: %+v", request)
			return
		}
		requests.Add(1)
		data, err := cbor.Marshal(proxmox.GuestDetails{
			Type:   "qemu",
			Status: json.RawMessage(`{"status":"running"}`),
			Config: json.RawMessage(`{"cores":4}`),
		})
		if err == nil {
			err = cbor.NewEncoder(s).Encode(common.AgentResponse{Data: data})
		}
		if err != nil {
			t.Error(err)
		}
	}}
	listener, err := net.Listen("tcp", "127.0.0.1:0")
	require.NoError(t, err)
	t.Cleanup(func() { _ = agent.Close() })
	go func() { _ = agent.Serve(listener) }()
	host, port, err := net.SplitHostPort(listener.Addr().String())
	require.NoError(t, err)
	record, err := beszelTests.CreateRecord(hub, "systems", map[string]any{
		"name": "pve", "host": host, "port": port, "users": []string{owner.Id},
	})
	require.NoError(t, err)
	system, err := hub.GetSystemManager().GetSystem(record.Id)
	require.NoError(t, err)
	system.StopUpdater()
	for _, vmid := range []uint32{100, 102} {
		_, err = hub.DB().Insert("pve_guests", map[string]any{
			"id": systems.ProxmoxGuestId(record.Id, vmid), "system": record.Id, "vmid": vmid, "name": "web", "updated": 1,
		}).Execute()
		require.NoError(t, err)
	}

	base := "/api/beszel/proxmox/guest?system=" + record.Id
	for _, tc := range []struct {
		name, path, token string
		status            int
	}{
		{"owner", base + "&vmid=100", ownerToken, http.StatusOK},
		{"other user", base + "&vmid=100", otherToken, http.StatusNotFound},
		{"unauthenticated", base + "&vmid=100", "", http.StatusUnauthorized},
		{"agent error", base + "&vmid=102", ownerToken, http.StatusInternalServerError},
		{"unknown guest", base + "&vmid=101", ownerToken, http.StatusNotFound},
		{"invalid vmid", base + "&vmid=abc", ownerToken, http.StatusBadRequest},
		{"missing system", "/api/beszel/proxmox/guest?vmid=100", ownerToken, http.StatusBadRequest},
	} {
		t.Run(tc.name, func(t *testing.T) {
			req := httptest.NewRequest(http.MethodGet, tc.path, nil)
			req.Header.Set("Authorization", tc.token)
			recorder := httptest.NewRecorder()
			handler.ServeHTTP(recorder, req)
			response := recorder.Result()
			defer response.Body.Close()
			body, err := io.ReadAll(response.Body)
			require.NoError(t, err)
			require.Equal(t, tc.status, response.StatusCode, string(body))
			if tc.status == http.StatusOK {
				require.JSONEq(t, `{"type":"qemu","status":{"status":"running"},"config":{"cores":4}}`, string(body))
				require.Equal(t, "private, max-age=60", response.Header.Get("Cache-Control"))
			}
			if tc.status == http.StatusInternalServerError {
				require.Contains(t, string(body), "595 connection refused", "shows the agent's message")
				require.Empty(t, response.Header.Get("Cache-Control"))
			}
		})
	}
	require.EqualValues(t, 2, requests.Load(), "only authorized requests for known guests reach the agent, once each")
}
