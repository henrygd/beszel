//go:build testing

package agent

import (
	"fmt"
	"net/http"
	"net/http/httptest"
	"runtime"
	"sync/atomic"
	"testing"

	"github.com/fxamacker/cbor/v2"
	"github.com/henrygd/beszel"
	"github.com/henrygd/beszel/internal/common"
	"github.com/stretchr/testify/assert"
	"github.com/stretchr/testify/require"
)

var allFeatures = []string{featureContainers, featureGPU, featureSmart, featureSystemd}

func TestCapabilitiesAnswer(t *testing.T) {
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
		}, caps.Unavailable)
	})

	t.Run("nil managers", func(t *testing.T) {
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
		}, caps.Unavailable)
	})

	t.Run("managers without their source", func(t *testing.T) {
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
			assert.Equal(t, map[string]string{featureSystemd: "no systemd bus"}, caps.Unavailable)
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
