//go:build testing

package agent

import (
	"bytes"
	"encoding/json"
	"fmt"
	"io"
	"net/http"
	"net/http/httptest"
	"os"
	"path/filepath"
	"runtime"
	"sync/atomic"
	"testing"

	"github.com/fxamacker/cbor/v2"
	"github.com/henrygd/beszel"
	"github.com/henrygd/beszel/internal/common"
	"github.com/henrygd/beszel/internal/entities/system"
	"github.com/stretchr/testify/assert"
	"github.com/stretchr/testify/require"
)

var allFeatures = []string{featureContainers, featureGPU, featureSmart, featureSystemd, featureCron, featureTimers}

// useEmptyHostRoot points HOST_ROOT at an empty directory, so capability
// tests never probe the host's real crontabs.
func useEmptyHostRoot(t *testing.T) string {
	t.Helper()
	root := t.TempDir()
	t.Setenv("INFRARR_AGENT_HOST_ROOT", root)
	t.Setenv("INFRARR_AGENT_SKIP_CRON", "")
	return root
}

func TestCapabilitiesAnswer(t *testing.T) {
	useEmptyHostRoot(t)
	signer := newTestSigner(t)
	ra := startTestAgent(t, signer.PublicKey())

	resp := sshRequest(t, ra.addr, signer, common.GetCapabilities)
	require.Empty(t, resp.Error)
	assert.Nil(t, resp.Id, "a request without Id gets an answer without Id")
	require.NotEmpty(t, resp.Data, "capabilities are answered in field 7")

	// The shape the dashboard decodes: integer keys 0 to 4, all present.
	var raw map[int]cbor.RawMessage
	require.NoError(t, cbor.Unmarshal(resp.Data, &raw))
	assert.Len(t, raw, 5)
	for key := range 5 {
		assert.Contains(t, raw, key)
	}

	var caps common.Capabilities
	require.NoError(t, cbor.Unmarshal(resp.Data, &caps))
	assert.Equal(t, "infrarr-agent", caps.Agent)
	assert.Equal(t, beszel.Version, caps.Version)
	assert.Equal(t, "0.1.0", caps.Version)
	assert.Equal(t, "0.21.2", caps.Protocol)
	assert.NotNil(t, caps.Features)
	assert.NotNil(t, caps.Unavailable)

	// Each known feature is either available or explained, never both.
	seen := map[string]int{}
	for _, f := range caps.Features {
		seen[f]++
	}
	for f, reason := range caps.Unavailable {
		seen[f]++
		assert.NotEmpty(t, reason, f)
	}
	assert.Len(t, seen, len(allFeatures))
	for _, f := range allFeatures {
		assert.Equal(t, 1, seen[f], f)
	}
}

func TestCapabilitiesUnavailableReasons(t *testing.T) {
	t.Run("disabled by setting", func(t *testing.T) {
		useEmptyHostRoot(t)
		t.Setenv("INFRARR_AGENT_SKIP_CRON", "true")
		t.Setenv("INFRARR_AGENT_DOCKER_HOST", "")
		t.Setenv("INFRARR_AGENT_SKIP_GPU", "true")
		t.Setenv("INFRARR_AGENT_SKIP_SYSTEMD", "true")
		caps := (&Agent{}).capabilities()
		assert.Empty(t, caps.Features)
		assert.NotNil(t, caps.Features)
		assert.Equal(t, map[string]string{
			featureContainers: "disabled by setting",
			featureGPU:        "disabled by setting",
			featureSmart:      "smartctl not found",
			featureSystemd:    "disabled by setting",
			featureCron:       "disabled by setting",
			featureTimers:     "disabled by setting",
		}, caps.Unavailable)
	})

	t.Run("nil managers", func(t *testing.T) {
		useEmptyHostRoot(t)
		t.Setenv("INFRARR_AGENT_DOCKER_HOST", "unix:///nonexistent.sock")
		t.Setenv("INFRARR_AGENT_SKIP_GPU", "false")
		t.Setenv("INFRARR_AGENT_SKIP_SYSTEMD", "false")
		caps := (&Agent{}).capabilities()
		assert.Empty(t, caps.Features)
		assert.Equal(t, map[string]string{
			featureContainers: "no docker socket",
			featureGPU:        "no gpu",
			featureSmart:      "smartctl not found",
			featureSystemd:    "no systemd bus",
			featureCron:       "no readable crontab",
			featureTimers:     "no systemd bus",
		}, caps.Unavailable)
	})

	t.Run("managers without their source", func(t *testing.T) {
		useEmptyHostRoot(t)
		// Pinned so an ambient DOCKER_HOST cannot change the expected reason.
		t.Setenv("INFRARR_AGENT_DOCKER_HOST", "unix:///nonexistent.sock")
		t.Setenv("INFRARR_AGENT_SKIP_GPU", "false")
		t.Setenv("INFRARR_AGENT_SKIP_SYSTEMD", "false")
		// A docker manager that never reached the engine, and a SMART
		// manager kept only for eMMC/mdraid health (no smartctl).
		a := &Agent{dockerManager: &dockerManager{}, smartManager: &SmartManager{}}
		caps := a.capabilities()
		assert.Empty(t, caps.Features)
		assert.Equal(t, "no docker socket", caps.Unavailable[featureContainers])
		assert.Equal(t, "smartctl not found", caps.Unavailable[featureSmart])
	})

	t.Run("all active", func(t *testing.T) {
		root := useEmptyHostRoot(t)
		require.NoError(t, os.MkdirAll(filepath.Join(root, "etc"), 0o755))
		require.NoError(t, os.WriteFile(filepath.Join(root, "etc/crontab"), []byte("@daily root /bin/true\n"), 0o644))
		dm := &dockerManager{}
		dm.reachable.Store(true)
		a := &Agent{
			dockerManager:  dm,
			gpuManager:     &GPUManager{},
			smartManager:   &SmartManager{smartctlPath: "smartctl"},
			systemdManager: &systemdManager{},
		}
		caps := a.capabilities()
		if runtime.GOOS == "linux" {
			assert.Equal(t, allFeatures, caps.Features)
			assert.Empty(t, caps.Unavailable)
		} else {
			assert.Equal(t, []string{featureContainers, featureGPU, featureSmart}, caps.Features)
			assert.Equal(t, map[string]string{featureSystemd: "no systemd bus", featureTimers: "no systemd bus",
				featureCron: "no readable crontab"}, caps.Unavailable)
		}
		assert.NotNil(t, caps.Unavailable)
	})
}

func TestDockerReachableFollowsRequests(t *testing.T) {
	var down atomic.Bool
	server := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		if down.Load() {
			w.WriteHeader(http.StatusServiceUnavailable)
			return
		}
		switch r.URL.EscapedPath() {
		case "/containers/json":
			fmt.Fprint(w, `[]`)
		case "/version":
			fmt.Fprint(w, `{"Version":"25.1.0"}`)
		}
	}))
	defer server.Close()
	dm := newDockerManagerForVersionTest(server)
	assert.False(t, dm.reachable.Load(), "unknown until the engine answers")

	_, err := dm.getDockerStats(defaultCacheTimeMs)
	require.NoError(t, err)
	assert.True(t, dm.reachable.Load(), "a successful container list means the engine is reachable")

	down.Store(true)
	_, err = dm.getDockerStats(defaultCacheTimeMs)
	require.Error(t, err)
	assert.False(t, dm.reachable.Load(), "a failed container list means the engine is not reachable")

	down.Store(false)
	_, err = dm.getDockerStats(defaultCacheTimeMs)
	require.NoError(t, err)
	require.True(t, dm.reachable.Load())
	server.Close()
	_, err = dm.getDockerStats(defaultCacheTimeMs)
	require.Error(t, err)
	assert.False(t, dm.reachable.Load(), "a connection error means the engine is not reachable")

	probeServer := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, _ *http.Request) {
		fmt.Fprint(w, `{"Version":"25.1.0"}`)
	}))
	defer probeServer.Close()
	probe := newDockerManagerForVersionTest(probeServer)
	ok, err := probe.checkDockerVersion()
	require.NoError(t, err)
	assert.True(t, ok)
	assert.True(t, probe.reachable.Load(), "a successful start-up probe means the engine is reachable")
}

// TestCapabilitiesNeedCallerIdentification pins what a caller gets for
// request 100 when its SSH identification is missing or older than
// MinVersionAgentResponse: the legacy one-shot stats payload, never the
// capabilities answer. Callers must identify as beszel_<version>.
func TestCapabilitiesNeedCallerIdentification(t *testing.T) {
	tests := []struct {
		name          string
		clientVersion string
		cborFormat    bool
	}{
		{name: "no beszel identification", clientVersion: "SSH-2.0-OpenSSH_9.6", cborFormat: false},
		{name: "identification older than the minimum", clientVersion: "SSH-2.0-beszel_0.12.0", cborFormat: true},
	}
	for _, tt := range tests {
		t.Run(tt.name, func(t *testing.T) {
			client := dialTestAgentClient(t, tt.clientVersion)
			session, err := client.NewSession()
			require.NoError(t, err)
			defer func() { _ = session.Close() }()
			stdout, err := session.StdoutPipe()
			require.NoError(t, err)
			stdin, err := session.StdinPipe()
			require.NoError(t, err)
			require.NoError(t, session.Shell())
			// The agent does not read the request on this path; a write
			// error after it closed the session is irrelevant here.
			_ = cbor.NewEncoder(stdin).Encode(common.HubRequest[any]{Action: common.GetCapabilities})
			_ = stdin.Close()

			output := waitSessionOutput(t, func() ([]byte, error) { return io.ReadAll(stdout) })
			require.NotEmpty(t, output)

			var data system.CombinedData
			if tt.cborFormat {
				dec := cbor.NewDecoder(bytes.NewReader(output))
				require.NoError(t, dec.Decode(&data), "payload must be CBOR stats")
				var extra any
				require.ErrorIs(t, dec.Decode(&extra), io.EOF, "exactly one payload")
			} else {
				dec := json.NewDecoder(bytes.NewReader(output))
				require.NoError(t, dec.Decode(&data), "payload must be JSON stats")
				var extra map[string]any
				require.ErrorIs(t, dec.Decode(&extra), io.EOF, "exactly one payload")
			}
			assert.Equal(t, system.ConnectionTypeSSH, data.Info.ConnectionType,
				"the legacy stats payload is answered")
		})
	}
}
