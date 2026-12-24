//go:build testing

package agent

import (
	"bytes"
	"context"
	"encoding/json"
	"errors"
	"fmt"
	"io"
	"math"
	"net"
	"net/http"
	"net/http/httptest"
	"os"
	"strings"
	"sync"
	"testing"
	"time"

	"github.com/henrygd/beszel/agent/deltatracker"
	"github.com/henrygd/beszel/agent/utils"
	"github.com/henrygd/beszel/internal/entities/container"
	"github.com/stretchr/testify/assert"
	"github.com/stretchr/testify/require"
)

var defaultCacheTimeMs = uint16(60_000)

type recordingRoundTripper struct {
	statusCode  int
	body        string
	contentType string
	called      bool
	lastPath    string
	lastQuery   map[string]string
}

type roundTripFunc func(*http.Request) (*http.Response, error)

func (fn roundTripFunc) RoundTrip(req *http.Request) (*http.Response, error) {
	return fn(req)
}

func (rt *recordingRoundTripper) RoundTrip(req *http.Request) (*http.Response, error) {
	rt.called = true
	rt.lastPath = req.URL.EscapedPath()
	rt.lastQuery = map[string]string{}
	for key, values := range req.URL.Query() {
		if len(values) > 0 {
			rt.lastQuery[key] = values[0]
		}
	}
	resp := &http.Response{
		StatusCode: rt.statusCode,
		Status:     "200 OK",
		Header:     make(http.Header),
		Body:       io.NopCloser(strings.NewReader(rt.body)),
		Request:    req,
	}
	if rt.contentType != "" {
		resp.Header.Set("Content-Type", rt.contentType)
	}
	return resp, nil
}

// cycleCpuDeltas cycles the CPU tracking data for a specific cache time interval
func (dm *dockerManager) cycleCpuDeltas(cacheTimeMs uint16) {
	// Clear the CPU tracking maps for this cache time interval
	if dm.lastCpuContainer[cacheTimeMs] != nil {
		clear(dm.lastCpuContainer[cacheTimeMs])
	}
	if dm.lastCpuSystem[cacheTimeMs] != nil {
		clear(dm.lastCpuSystem[cacheTimeMs])
	}
}

func TestCalculateBlockIOTotals(t *testing.T) {
	tests := []struct {
		name          string
		blkioStats    *container.BlkioStats
		expectedRead  uint64
		expectedWrite uint64
		available     bool
	}{
		{name: "nil stats"},
		{name: "nil entries", blkioStats: &container.BlkioStats{}},
		{
			name:       "empty entries",
			blkioStats: &container.BlkioStats{IoServiceBytesRecursive: []container.BlkioStatEntry{}},
			available:  true,
		},
		{
			name: "one read entry",
			blkioStats: &container.BlkioStats{IoServiceBytesRecursive: []container.BlkioStatEntry{
				{Major: 8, Minor: 0, Op: "Read", Value: 100},
			}},
			expectedRead: 100,
			available:    true,
		},
		{
			name: "one write entry",
			blkioStats: &container.BlkioStats{IoServiceBytesRecursive: []container.BlkioStatEntry{
				{Major: 8, Minor: 0, Op: "Write", Value: 200},
			}},
			expectedWrite: 200,
			available:     true,
		},
		{
			name: "multiple devices",
			blkioStats: &container.BlkioStats{IoServiceBytesRecursive: []container.BlkioStatEntry{
				{Major: 8, Minor: 0, Op: "Read", Value: 100},
				{Major: 8, Minor: 16, Op: "Read", Value: 200},
			}},
			expectedRead: 300,
			available:    true,
		},
		{
			name: "multiple reads and writes",
			blkioStats: &container.BlkioStats{IoServiceBytesRecursive: []container.BlkioStatEntry{
				{Op: "Read", Value: 100},
				{Op: "Write", Value: 200},
				{Op: "Read", Value: 300},
				{Op: "Write", Value: 400},
			}},
			expectedRead:  400,
			expectedWrite: 600,
			available:     true,
		},
		{
			name: "operation casing",
			blkioStats: &container.BlkioStats{IoServiceBytesRecursive: []container.BlkioStatEntry{
				{Op: "read", Value: 10},
				{Op: "READ", Value: 20},
				{Op: "Write", Value: 30},
				{Op: "wRiTe", Value: 40},
			}},
			expectedRead:  30,
			expectedWrite: 70,
			available:     true,
		},
		{
			name: "total ignored",
			blkioStats: &container.BlkioStats{IoServiceBytesRecursive: []container.BlkioStatEntry{
				{Op: "Read", Value: 10},
				{Op: "Total", Value: 999},
			}},
			expectedRead: 10,
			available:    true,
		},
		{
			name: "other operations ignored",
			blkioStats: &container.BlkioStats{IoServiceBytesRecursive: []container.BlkioStatEntry{
				{Op: "Sync", Value: 1},
				{Op: "Async", Value: 2},
				{Op: "Discard", Value: 3},
				{Op: "", Value: 4},
				{Op: "unknown", Value: 5},
			}},
			available: true,
		},
		{
			name: "read overflow",
			blkioStats: &container.BlkioStats{IoServiceBytesRecursive: []container.BlkioStatEntry{
				{Op: "Write", Value: 7},
				{Op: "Read", Value: math.MaxUint64},
				{Op: "Read", Value: 1},
			}},
		},
		{
			name: "write overflow",
			blkioStats: &container.BlkioStats{IoServiceBytesRecursive: []container.BlkioStatEntry{
				{Op: "Read", Value: 7},
				{Op: "Write", Value: math.MaxUint64},
				{Op: "Write", Value: 1},
			}},
		},
	}

	for _, test := range tests {
		t.Run(test.name, func(t *testing.T) {
			readBytes, writeBytes, available := calculateBlockIOTotals(test.blkioStats)
			assert.Equal(t, test.expectedRead, readBytes)
			assert.Equal(t, test.expectedWrite, writeBytes)
			assert.Equal(t, test.available, available)
		})
	}
}

func testBlockIOStats(readBytes, writeBytes uint64) *container.BlkioStats {
	return &container.BlkioStats{IoServiceBytesRecursive: []container.BlkioStatEntry{
		{Op: "Read", Value: readBytes},
		{Op: "Write", Value: writeBytes},
	}}
}

func requireDiskIORates(t *testing.T, rates *[2]uint64, expected [2]uint64) {
	t.Helper()
	require.NotNil(t, rates)
	assert.Equal(t, expected, *rates)
}

func TestCalculateBlockIORatesAvailability(t *testing.T) {
	collectionTime := time.Unix(100, 0)

	t.Run("unavailable is nil", func(t *testing.T) {
		dm := &dockerManager{}
		assert.Nil(t, dm.calculateBlockIORates("container", nil, 1000, collectionTime))
	})

	t.Run("explicit empty is supported", func(t *testing.T) {
		dm := &dockerManager{}
		empty := &container.BlkioStats{IoServiceBytesRecursive: []container.BlkioStatEntry{}}
		requireDiskIORates(t, dm.calculateBlockIORates("container", empty, 1000, collectionTime), [2]uint64{})
	})

	t.Run("first valid sample is supported idle", func(t *testing.T) {
		dm := &dockerManager{}
		requireDiskIORates(t, dm.calculateBlockIORates("container", testBlockIOStats(100, 200), 1000, collectionTime), [2]uint64{})
	})
}

func TestCalculateBlockIORatesDeltas(t *testing.T) {
	tests := []struct {
		name     string
		elapsed  time.Duration
		initial  [2]uint64
		current  [2]uint64
		expected [2]uint64
	}{
		{
			name:     "one second",
			elapsed:  time.Second,
			initial:  [2]uint64{100, 200},
			current:  [2]uint64{1100, 2200},
			expected: [2]uint64{1000, 2000},
		},
		{
			name:     "non one second interval",
			elapsed:  2500 * time.Millisecond,
			initial:  [2]uint64{100, 200},
			current:  [2]uint64{2600, 5200},
			expected: [2]uint64{1000, 2000},
		},
		{
			name:     "directions tracked independently",
			elapsed:  time.Second,
			initial:  [2]uint64{1000, 2000},
			current:  [2]uint64{1123, 2456},
			expected: [2]uint64{123, 456},
		},
	}

	for _, test := range tests {
		t.Run(test.name, func(t *testing.T) {
			dm := &dockerManager{}
			firstCollection := time.Unix(100, 0)
			dm.calculateBlockIORates("container", testBlockIOStats(test.initial[0], test.initial[1]), 1000, firstCollection)
			dm.finishBlockIOCollection(1000, firstCollection)

			rates := dm.calculateBlockIORates("container", testBlockIOStats(test.current[0], test.current[1]), 1000, firstCollection.Add(test.elapsed))
			requireDiskIORates(t, rates, test.expected)
		})
	}
}

func TestCalculateBlockIORatesCounterResets(t *testing.T) {
	tests := []struct {
		name     string
		current  [2]uint64
		expected [2]uint64
	}{
		{name: "read reset", current: [2]uint64{100, 2000}, expected: [2]uint64{0, 1000}},
		{name: "write reset", current: [2]uint64{2000, 100}, expected: [2]uint64{1000, 0}},
		{name: "both reset", current: [2]uint64{100, 200}, expected: [2]uint64{0, 0}},
	}

	for _, test := range tests {
		t.Run(test.name, func(t *testing.T) {
			dm := &dockerManager{}
			firstCollection := time.Unix(100, 0)
			dm.calculateBlockIORates("container", testBlockIOStats(1000, 1000), 1000, firstCollection)
			dm.finishBlockIOCollection(1000, firstCollection)

			resetCollection := firstCollection.Add(time.Second)
			rates := dm.calculateBlockIORates("container", testBlockIOStats(test.current[0], test.current[1]), 1000, resetCollection)
			requireDiskIORates(t, rates, test.expected)
			dm.finishBlockIOCollection(1000, resetCollection)

			recoveryCollection := resetCollection.Add(time.Second)
			rates = dm.calculateBlockIORates("container", testBlockIOStats(test.current[0]+500, test.current[1]+700), 1000, recoveryCollection)
			requireDiskIORates(t, rates, [2]uint64{500, 700})
		})
	}
}

func TestCalculateBlockIORatesUnavailableClearsBaseline(t *testing.T) {
	dm := &dockerManager{}
	cacheTimeMs := uint16(1000)
	firstCollection := time.Unix(100, 0)
	dm.calculateBlockIORates("container", testBlockIOStats(100, 200), cacheTimeMs, firstCollection)
	dm.finishBlockIOCollection(cacheTimeMs, firstCollection)

	unavailableCollection := firstCollection.Add(time.Second)
	assert.Nil(t, dm.calculateBlockIORates("container", nil, cacheTimeMs, unavailableCollection))
	dm.finishBlockIOCollection(cacheTimeMs, unavailableCollection)

	reappearedCollection := unavailableCollection.Add(time.Second)
	rates := dm.calculateBlockIORates("container", testBlockIOStats(1100, 2200), cacheTimeMs, reappearedCollection)
	requireDiskIORates(t, rates, [2]uint64{})
}

func TestCalculateBlockIORatesInvalidElapsedTime(t *testing.T) {
	tests := []struct {
		name    string
		elapsed time.Duration
	}{
		{name: "zero", elapsed: 0},
		{name: "negative", elapsed: -time.Second},
	}

	for _, test := range tests {
		t.Run(test.name, func(t *testing.T) {
			dm := &dockerManager{}
			cacheTimeMs := uint16(1000)
			firstCollection := time.Unix(100, 0)
			dm.calculateBlockIORates("container", testBlockIOStats(100, 200), cacheTimeMs, firstCollection)
			dm.finishBlockIOCollection(cacheTimeMs, firstCollection)

			invalidCollection := firstCollection.Add(test.elapsed)
			rates := dm.calculateBlockIORates("container", testBlockIOStats(200, 400), cacheTimeMs, invalidCollection)
			requireDiskIORates(t, rates, [2]uint64{})
			dm.finishBlockIOCollection(cacheTimeMs, invalidCollection)

			recoveryCollection := invalidCollection.Add(time.Second)
			rates = dm.calculateBlockIORates("container", testBlockIOStats(300, 600), cacheTimeMs, recoveryCollection)
			requireDiskIORates(t, rates, [2]uint64{100, 200})
		})
	}
}

func TestCalculateBlockIORatesRejectsAbsurdRatesIndependently(t *testing.T) {
	tests := []struct {
		name     string
		current  [2]uint64
		expected [2]uint64
	}{
		{
			name:     "read above ceiling",
			current:  [2]uint64{maxBlockIORateBps + 1, 123},
			expected: [2]uint64{0, 123},
		},
		{
			name:     "write above ceiling",
			current:  [2]uint64{123, maxBlockIORateBps + 1},
			expected: [2]uint64{123, 0},
		},
	}

	for _, test := range tests {
		t.Run(test.name, func(t *testing.T) {
			dm := &dockerManager{}
			firstCollection := time.Unix(100, 0)
			dm.calculateBlockIORates("container", testBlockIOStats(0, 0), 1000, firstCollection)
			dm.finishBlockIOCollection(1000, firstCollection)

			absurdCollection := firstCollection.Add(time.Second)
			rates := dm.calculateBlockIORates("container", testBlockIOStats(test.current[0], test.current[1]), 1000, absurdCollection)
			requireDiskIORates(t, rates, test.expected)
			dm.finishBlockIOCollection(1000, absurdCollection)

			recoveryCollection := absurdCollection.Add(time.Second)
			rates = dm.calculateBlockIORates("container", testBlockIOStats(test.current[0]+10, test.current[1]+20), 1000, recoveryCollection)
			requireDiskIORates(t, rates, [2]uint64{10, 20})
		})
	}
}

func TestBlockIOStateIsolationBetweenCacheTimes(t *testing.T) {
	dm := &dockerManager{}
	firstCollection := time.Unix(100, 0)
	dm.calculateBlockIORates("container", testBlockIOStats(100, 200), 1000, firstCollection)
	dm.finishBlockIOCollection(1000, firstCollection)

	requireDiskIORates(t, dm.calculateBlockIORates("container", testBlockIOStats(1000, 2000), 60000, firstCollection.Add(time.Second)), [2]uint64{})
	requireDiskIORates(t, dm.calculateBlockIORates("container", testBlockIOStats(1100, 2200), 1000, firstCollection.Add(time.Second)), [2]uint64{1000, 2000})
}

func TestBlockIOUnavailableClearsOnlyItsCacheTime(t *testing.T) {
	dm := &dockerManager{}
	firstCollection := time.Unix(100, 0)
	dm.calculateBlockIORates("container", testBlockIOStats(100, 200), 1000, firstCollection)
	dm.finishBlockIOCollection(1000, firstCollection)
	dm.calculateBlockIORates("container", testBlockIOStats(1000, 2000), 60000, firstCollection)
	dm.finishBlockIOCollection(60000, firstCollection)

	assert.Nil(t, dm.calculateBlockIORates("container", nil, 1000, firstCollection.Add(time.Second)))
	dm.finishBlockIOCollection(1000, firstCollection.Add(time.Second))

	rates := dm.calculateBlockIORates("container", testBlockIOStats(1100, 2200), 60000, firstCollection.Add(time.Second))
	requireDiskIORates(t, rates, [2]uint64{100, 200})
}

func TestBlockIOCollectionTimestampSharedAcrossContainers(t *testing.T) {
	dm := &dockerManager{}
	firstCollection := time.Unix(100, 0)
	requireDiskIORates(t, dm.calculateBlockIORates("one", testBlockIOStats(100, 200), 1000, firstCollection), [2]uint64{})
	requireDiskIORates(t, dm.calculateBlockIORates("two", testBlockIOStats(300, 400), 1000, firstCollection), [2]uint64{})
	dm.finishBlockIOCollection(1000, firstCollection)

	secondCollection := firstCollection.Add(2 * time.Second)
	requireDiskIORates(t, dm.calculateBlockIORates("one", testBlockIOStats(300, 600), 1000, secondCollection), [2]uint64{100, 200})
	requireDiskIORates(t, dm.calculateBlockIORates("two", testBlockIOStats(900, 1200), 1000, secondCollection), [2]uint64{300, 400})
}

func TestCleanupBlockIOContainersRemovesStaleBaselines(t *testing.T) {
	dm := &dockerManager{}
	firstCollection := time.Unix(100, 0)
	dm.calculateBlockIORates("stale", testBlockIOStats(100, 200), 1000, firstCollection)
	dm.finishBlockIOCollection(1000, firstCollection)
	dm.calculateBlockIORates("stale", testBlockIOStats(300, 400), 60000, firstCollection)
	dm.finishBlockIOCollection(60000, firstCollection)

	dm.cleanupBlockIOContainers(map[string]struct{}{})
	for _, state := range dm.blockIOStates {
		assert.NotContains(t, state.baselines, "stale")
	}

	rates := dm.calculateBlockIORates("stale", testBlockIOStats(1000, 2000), 1000, firstCollection.Add(time.Second))
	requireDiskIORates(t, rates, [2]uint64{})
}

func TestCalculateMemoryUsage(t *testing.T) {
	tests := []struct {
		name        string
		apiStats    *container.ApiStats
		isWindows   bool
		expected    uint64
		expectError bool
	}{
		{
			name: "Linux with valid memory stats",
			apiStats: &container.ApiStats{
				MemoryStats: container.MemoryStats{
					Usage: 1048576, // 1MB
					Stats: container.MemoryStatsStats{
						Cache:        524288, // 512KB
						InactiveFile: 262144, // 256KB
					},
				},
			},
			isWindows:   false,
			expected:    786432, // 1MB - 256KB (inactive_file takes precedence) = 768KB
			expectError: false,
		},
		{
			name: "Linux with zero cache uses inactive_file",
			apiStats: &container.ApiStats{
				MemoryStats: container.MemoryStats{
					Usage: 1048576, // 1MB
					Stats: container.MemoryStatsStats{
						Cache:        0,
						InactiveFile: 262144, // 256KB
					},
				},
			},
			isWindows:   false,
			expected:    786432, // 1MB - 256KB = 768KB
			expectError: false,
		},
		{
			name: "Windows with valid memory stats",
			apiStats: &container.ApiStats{
				MemoryStats: container.MemoryStats{
					PrivateWorkingSet: 524288, // 512KB
				},
			},
			isWindows:   true,
			expected:    524288,
			expectError: false,
		},
		{
			name: "Linux with zero usage returns error",
			apiStats: &container.ApiStats{
				MemoryStats: container.MemoryStats{
					Usage: 0,
					Stats: container.MemoryStatsStats{
						Cache:        0,
						InactiveFile: 0,
					},
				},
			},
			isWindows:   false,
			expected:    0,
			expectError: true,
		},
	}

	for _, tt := range tests {
		t.Run(tt.name, func(t *testing.T) {
			result, err := calculateMemoryUsage(tt.apiStats, tt.isWindows)

			if tt.expectError {
				assert.Error(t, err)
			} else {
				assert.NoError(t, err)
				assert.Equal(t, tt.expected, result)
			}
		})
	}
}

func TestBuildDockerContainerEndpoint(t *testing.T) {
	t.Run("valid container ID builds escaped endpoint", func(t *testing.T) {
		endpoint, err := buildDockerContainerEndpoint("0123456789ab", "json", nil)
		require.NoError(t, err)
		assert.Equal(t, "http://localhost/containers/0123456789ab/json", endpoint)
	})

	t.Run("invalid container ID is rejected", func(t *testing.T) {
		_, err := buildDockerContainerEndpoint("../../version", "json", nil)
		require.Error(t, err)
		assert.Contains(t, err.Error(), "invalid container id")
	})
}

func TestContainerDetailsRequestsValidateContainerID(t *testing.T) {
	rt := &recordingRoundTripper{
		statusCode: 200,
		body:       `{"Config":{"Env":["SECRET=1"]}}`,
	}
	dm := &dockerManager{
		client: &http.Client{Transport: rt},
	}

	_, err := dm.getContainerInfo(context.Background(), "../version")
	require.Error(t, err)
	assert.Contains(t, err.Error(), "invalid container id")
	assert.False(t, rt.called, "request should be rejected before dispatching to Docker API")
}

func TestContainerDetailsRequestsUseExpectedDockerPaths(t *testing.T) {
	t.Run("container info uses container json endpoint", func(t *testing.T) {
		rt := &recordingRoundTripper{
			statusCode: 200,
			body:       `{"Config":{"Env":["SECRET=1"]},"Name":"demo"}`,
		}
		dm := &dockerManager{
			client: &http.Client{Transport: rt},
		}

		body, err := dm.getContainerInfo(context.Background(), "0123456789ab")
		require.NoError(t, err)
		assert.True(t, rt.called)
		assert.Equal(t, "/containers/0123456789ab/json", rt.lastPath)
		assert.NotContains(t, string(body), "SECRET=1", "sensitive env vars should be removed")
	})

	t.Run("container logs uses expected endpoint and query params", func(t *testing.T) {
		rt := &recordingRoundTripper{
			statusCode: 200,
			body:       "line1\nline2\n",
		}
		dm := &dockerManager{
			client: &http.Client{Transport: rt},
		}

		logs, err := dm.getLogs(context.Background(), "abcdef123456")
		require.NoError(t, err)
		assert.True(t, rt.called)
		assert.Equal(t, "/containers/abcdef123456/logs", rt.lastPath)
		assert.Equal(t, "1", rt.lastQuery["stdout"])
		assert.Equal(t, "1", rt.lastQuery["stderr"])
		assert.Equal(t, "200", rt.lastQuery["tail"])
		assert.Equal(t, "line1\nline2\n", logs)
	})
}

func TestGetPodmanContainerHealth(t *testing.T) {
	called := false
	dm := &dockerManager{
		client: &http.Client{Transport: roundTripFunc(func(req *http.Request) (*http.Response, error) {
			called = true
			assert.Equal(t, "/containers/0123456789ab/json", req.URL.EscapedPath())
			return &http.Response{
				StatusCode: http.StatusOK,
				Status:     "200 OK",
				Header:     make(http.Header),
				Body:       io.NopCloser(strings.NewReader(`{"State":{"Health":{"Status":"healthy"}}}`)),
				Request:    req,
			}, nil
		})},
	}

	health, err := dm.getPodmanContainerHealth("0123456789ab")
	require.NoError(t, err)
	assert.True(t, called)
	assert.Equal(t, container.DockerHealthHealthy, health)
}

func TestValidateCpuPercentage(t *testing.T) {
	tests := []struct {
		name          string
		cpuPct        float64
		containerName string
		expectError   bool
		expectedError string
	}{
		{
			name:          "valid CPU percentage",
			cpuPct:        50.5,
			containerName: "test-container",
			expectError:   false,
		},
		{
			name:          "zero CPU percentage",
			cpuPct:        0.0,
			containerName: "test-container",
			expectError:   false,
		},
		{
			name:          "CPU percentage over 100",
			cpuPct:        150.5,
			containerName: "test-container",
			expectError:   true,
			expectedError: "test-container cpu pct greater than 100: 150.5",
		},
		{
			name:          "CPU percentage exactly 100",
			cpuPct:        100.0,
			containerName: "test-container",
			expectError:   false,
		},
		{
			name:          "negative CPU percentage",
			cpuPct:        -10.0,
			containerName: "test-container",
			expectError:   false, // Function only checks for > 100, not negative
		},
	}

	for _, tt := range tests {
		t.Run(tt.name, func(t *testing.T) {
			err := validateCpuPercentage(tt.cpuPct, tt.containerName)

			if tt.expectError {
				assert.Error(t, err)
				assert.Contains(t, err.Error(), tt.expectedError)
			} else {
				assert.NoError(t, err)
			}
		})
	}
}

func TestUpdateContainerStatsValues(t *testing.T) {
	stats := &container.Stats{
		Name:         "test-container",
		Cpu:          0.0,
		Mem:          0.0,
		PrevReadTime: time.Time{},
	}

	testTime := time.Now()
	updateContainerStatsValues(stats, 75.5, 1048576, 524288, 262144, testTime)

	// Check CPU percentage (should be rounded to 2 decimals)
	assert.Equal(t, 75.5, stats.Cpu)

	// Check memory (should be converted to MB: 1048576 bytes = 1 MB)
	assert.Equal(t, 1.0, stats.Mem)

	// Check bandwidth (raw bytes)
	assert.Equal(t, [2]uint64{524288, 262144}, stats.Bandwidth)

	// Deprecated fields are no longer populated
	assert.Zero(t, stats.NetworkSent)
	assert.Zero(t, stats.NetworkRecv)

	// Check read time
	assert.Equal(t, testTime, stats.PrevReadTime)
}

func TestInitializeCpuTracking(t *testing.T) {
	dm := &dockerManager{
		lastCpuContainer: make(map[uint16]map[string]uint64),
		lastCpuSystem:    make(map[uint16]map[string]uint64),
		lastCpuReadTime:  make(map[uint16]map[string]time.Time),
	}

	cacheTimeMs := uint16(30000)

	// Test initializing a new cache time
	dm.initializeCpuTracking(cacheTimeMs)

	// Check that maps were created
	assert.NotNil(t, dm.lastCpuContainer[cacheTimeMs])
	assert.NotNil(t, dm.lastCpuSystem[cacheTimeMs])
	assert.NotNil(t, dm.lastCpuReadTime[cacheTimeMs])
	assert.Empty(t, dm.lastCpuContainer[cacheTimeMs])
	assert.Empty(t, dm.lastCpuSystem[cacheTimeMs])

	// Test initializing existing cache time (should not overwrite)
	dm.lastCpuContainer[cacheTimeMs]["test"] = 100
	dm.lastCpuSystem[cacheTimeMs]["test"] = 200

	dm.initializeCpuTracking(cacheTimeMs)

	// Should still have the existing values
	assert.Equal(t, uint64(100), dm.lastCpuContainer[cacheTimeMs]["test"])
	assert.Equal(t, uint64(200), dm.lastCpuSystem[cacheTimeMs]["test"])
}

func TestGetCpuPreviousValues(t *testing.T) {
	dm := &dockerManager{
		lastCpuContainer: map[uint16]map[string]uint64{
			30000: {"container1": 100, "container2": 200},
		},
		lastCpuSystem: map[uint16]map[string]uint64{
			30000: {"container1": 150, "container2": 250},
		},
	}

	// Test getting existing values
	container, system := dm.getCpuPreviousValues(30000, "container1")
	assert.Equal(t, uint64(100), container)
	assert.Equal(t, uint64(150), system)

	// Test getting non-existing container
	container, system = dm.getCpuPreviousValues(30000, "nonexistent")
	assert.Equal(t, uint64(0), container)
	assert.Equal(t, uint64(0), system)

	// Test getting non-existing cache time
	container, system = dm.getCpuPreviousValues(60000, "container1")
	assert.Equal(t, uint64(0), container)
	assert.Equal(t, uint64(0), system)
}

func TestSetCpuCurrentValues(t *testing.T) {
	dm := &dockerManager{
		lastCpuContainer: make(map[uint16]map[string]uint64),
		lastCpuSystem:    make(map[uint16]map[string]uint64),
	}

	cacheTimeMs := uint16(30000)
	containerId := "test-container"

	// Initialize the cache time maps first
	dm.initializeCpuTracking(cacheTimeMs)

	// Set values
	dm.setCpuCurrentValues(cacheTimeMs, containerId, 500, 750)

	// Check that values were set
	assert.Equal(t, uint64(500), dm.lastCpuContainer[cacheTimeMs][containerId])
	assert.Equal(t, uint64(750), dm.lastCpuSystem[cacheTimeMs][containerId])
}

func TestCalculateNetworkStats(t *testing.T) {
	// Create docker manager with tracker maps
	dm := &dockerManager{
		networkSentTrackers: make(map[uint16]*deltatracker.DeltaTracker[string, uint64]),
		networkRecvTrackers: make(map[uint16]*deltatracker.DeltaTracker[string, uint64]),
		lastNetworkReadTime: make(map[uint16]map[string]time.Time),
	}

	cacheTimeMs := uint16(30000)

	// Pre-populate tracker for this cache time with initial values
	sentTracker := deltatracker.NewDeltaTracker[string, uint64]()
	recvTracker := deltatracker.NewDeltaTracker[string, uint64]()
	sentTracker.Set("container1", 1000)
	recvTracker.Set("container1", 800)
	sentTracker.Cycle() // Move to previous
	recvTracker.Cycle()

	dm.networkSentTrackers[cacheTimeMs] = sentTracker
	dm.networkRecvTrackers[cacheTimeMs] = recvTracker

	// Set per-cache-time network read time (1 second ago)
	dm.lastNetworkReadTime[cacheTimeMs] = map[string]time.Time{
		"container1": time.Now().Add(-time.Second),
	}

	ctr := &container.ApiInfo{
		IdShort: "container1",
	}

	apiStats := &container.ApiStats{
		Networks: map[string]container.NetworkStats{
			"eth0": {TxBytes: 2000, RxBytes: 1800}, // New values
		},
	}

	// Test with initialized container
	sent, recv := dm.calculateNetworkStats(ctr, apiStats, "test-container", cacheTimeMs)

	// Should return calculated byte rates per second
	assert.GreaterOrEqual(t, sent, uint64(0))
	assert.GreaterOrEqual(t, recv, uint64(0))

	// Cycle and test one-direction change (Tx only) is reflected independently
	dm.cycleNetworkDeltasForCacheTime(cacheTimeMs)
	dm.lastNetworkReadTime[cacheTimeMs]["container1"] = time.Now().Add(-time.Second)
	apiStats.Networks["eth0"] = container.NetworkStats{TxBytes: 2500, RxBytes: 1800} // +500 Tx only
	sent, recv = dm.calculateNetworkStats(ctr, apiStats, "test-container", cacheTimeMs)
	assert.Greater(t, sent, uint64(0))
	assert.Equal(t, uint64(0), recv)
}

// TestNetworkStatsCacheTimeIsolation verifies that frequent collections at one cache time
// (e.g. 1000ms) don't cause inflated rates at another cache time (e.g. 60000ms).
// This was a bug where PrevReadTime was shared, so the 60000ms tracker would see a
// large byte delta divided by a tiny elapsed time (set by the 1000ms path).
func TestNetworkStatsCacheTimeIsolation(t *testing.T) {
	dm := &dockerManager{
		networkSentTrackers: make(map[uint16]*deltatracker.DeltaTracker[string, uint64]),
		networkRecvTrackers: make(map[uint16]*deltatracker.DeltaTracker[string, uint64]),
		lastNetworkReadTime: make(map[uint16]map[string]time.Time),
	}

	ctr := &container.ApiInfo{IdShort: "container1"}
	fastCache := uint16(1000)
	slowCache := uint16(60000)

	// Baseline for both cache times at T=0 with 100 bytes total
	baseline := &container.ApiStats{
		Networks: map[string]container.NetworkStats{
			"eth0": {TxBytes: 100, RxBytes: 100},
		},
	}
	dm.calculateNetworkStats(ctr, baseline, "test", fastCache)
	dm.calculateNetworkStats(ctr, baseline, "test", slowCache)

	// Record read times and cycle both
	now := time.Now()
	dm.lastNetworkReadTime[fastCache] = map[string]time.Time{"container1": now}
	dm.lastNetworkReadTime[slowCache] = map[string]time.Time{"container1": now}
	dm.cycleNetworkDeltasForCacheTime(fastCache)
	dm.cycleNetworkDeltasForCacheTime(slowCache)

	// Simulate many fast (1000ms) collections over ~5 seconds, each adding 10 bytes
	totalBytes := uint64(100)
	for i := 0; i < 5; i++ {
		totalBytes += 10
		stats := &container.ApiStats{
			Networks: map[string]container.NetworkStats{
				"eth0": {TxBytes: totalBytes, RxBytes: totalBytes},
			},
		}
		// Set fast cache read time to 1 second ago
		dm.lastNetworkReadTime[fastCache]["container1"] = time.Now().Add(-time.Second)
		sent, _ := dm.calculateNetworkStats(ctr, stats, "test", fastCache)
		// Fast cache should see ~10 bytes/sec per interval
		assert.LessOrEqual(t, sent, uint64(100), "fast cache rate should be reasonable")
		dm.cycleNetworkDeltasForCacheTime(fastCache)
	}

	// Now do slow cache collection — total delta is 50 bytes over ~5 seconds
	// Set slow cache read time to 5 seconds ago (the actual elapsed time)
	dm.lastNetworkReadTime[slowCache]["container1"] = time.Now().Add(-5 * time.Second)
	finalStats := &container.ApiStats{
		Networks: map[string]container.NetworkStats{
			"eth0": {TxBytes: totalBytes, RxBytes: totalBytes},
		},
	}
	sent, _ := dm.calculateNetworkStats(ctr, finalStats, "test", slowCache)

	// Slow cache rate should be ~10 bytes/sec (50 bytes / 5 seconds), NOT 100x inflated
	assert.LessOrEqual(t, sent, uint64(100), "slow cache rate should NOT be inflated by fast cache collections")
	assert.GreaterOrEqual(t, sent, uint64(1), "slow cache should still report some traffic")
}

func TestDockerManagerCreation(t *testing.T) {
	// Test that dockerManager can be created without panicking
	dm := &dockerManager{
		lastCpuContainer:    make(map[uint16]map[string]uint64),
		lastCpuSystem:       make(map[uint16]map[string]uint64),
		lastCpuReadTime:     make(map[uint16]map[string]time.Time),
		networkSentTrackers: make(map[uint16]*deltatracker.DeltaTracker[string, uint64]),
		networkRecvTrackers: make(map[uint16]*deltatracker.DeltaTracker[string, uint64]),
		lastNetworkReadTime: make(map[uint16]map[string]time.Time),
	}

	assert.NotNil(t, dm)
	assert.NotNil(t, dm.lastCpuContainer)
	assert.NotNil(t, dm.lastCpuSystem)
	assert.NotNil(t, dm.networkSentTrackers)
	assert.NotNil(t, dm.networkRecvTrackers)
	assert.NotNil(t, dm.lastNetworkReadTime)
}

func TestCheckDockerVersion(t *testing.T) {
	tests := []struct {
		name            string
		statusCode      int
		body            string
		server          string
		expectSuccess   bool
		expectedGood    bool
		expectedPodman  bool
		expectError     bool
		expectedRequest string
	}{
		{
			name:            "good docker version",
			statusCode:      http.StatusOK,
			body:            `{"Version":"25.0.1"}`,
			expectSuccess:   true,
			expectedGood:    true,
			expectedPodman:  false,
			expectedRequest: "/version",
		},
		{
			name:            "old docker version",
			statusCode:      http.StatusOK,
			body:            `{"Version":"24.0.7"}`,
			expectSuccess:   true,
			expectedGood:    false,
			expectedPodman:  false,
			expectedRequest: "/version",
		},
		{
			name:            "podman from server header",
			statusCode:      http.StatusOK,
			body:            `{"Version":"5.5.0"}`,
			server:          "Libpod/5.5.0",
			expectSuccess:   true,
			expectedGood:    true,
			expectedPodman:  true,
			expectedRequest: "/version",
		},
		{
			name:            "non-200 response",
			statusCode:      http.StatusServiceUnavailable,
			body:            `"not ready"`,
			expectSuccess:   false,
			expectedGood:    false,
			expectedPodman:  false,
			expectError:     true,
			expectedRequest: "/version",
		},
	}

	for _, tt := range tests {
		t.Run(tt.name, func(t *testing.T) {
			requestCount := 0
			server := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
				requestCount++
				assert.Equal(t, tt.expectedRequest, r.URL.EscapedPath())
				if tt.server != "" {
					w.Header().Set("Server", tt.server)
				}
				w.WriteHeader(tt.statusCode)
				fmt.Fprint(w, tt.body)
			}))
			defer server.Close()

			dm := &dockerManager{
				client: &http.Client{
					Transport: &http.Transport{
						DialContext: func(_ context.Context, network, _ string) (net.Conn, error) {
							return net.Dial(network, server.Listener.Addr().String())
						},
					},
				},
			}

			success, err := dm.checkDockerVersion()

			assert.Equal(t, tt.expectSuccess, success)
			assert.Equal(t, tt.expectSuccess, dm.dockerVersionChecked)
			assert.Equal(t, tt.expectedGood, dm.goodDockerVersion)
			assert.Equal(t, tt.expectedPodman, dm.usingPodman)
			assert.Equal(t, 1, requestCount)
			if tt.expectError {
				require.Error(t, err)
			} else {
				require.NoError(t, err)
			}
		})
	}

	t.Run("request error", func(t *testing.T) {
		requestCount := 0
		dm := &dockerManager{
			client: &http.Client{
				Transport: &http.Transport{
					DialContext: func(_ context.Context, _, _ string) (net.Conn, error) {
						requestCount++
						return nil, errors.New("connection refused")
					},
				},
			},
		}

		success, err := dm.checkDockerVersion()

		assert.False(t, success)
		require.Error(t, err)
		assert.False(t, dm.dockerVersionChecked)
		assert.False(t, dm.goodDockerVersion)
		assert.False(t, dm.usingPodman)
		assert.Equal(t, 1, requestCount)
	})
}

// newDockerManagerForVersionTest creates a dockerManager wired to a test server.
func newDockerManagerForVersionTest(server *httptest.Server) *dockerManager {
	return &dockerManager{
		client: &http.Client{
			Transport: &http.Transport{
				DialContext: func(_ context.Context, network, _ string) (net.Conn, error) {
					return net.Dial(network, server.Listener.Addr().String())
				},
			},
		},
		containerStatsMap:   make(map[string]*container.Stats),
		lastCpuContainer:    make(map[uint16]map[string]uint64),
		lastCpuSystem:       make(map[uint16]map[string]uint64),
		lastCpuReadTime:     make(map[uint16]map[string]time.Time),
		networkSentTrackers: make(map[uint16]*deltatracker.DeltaTracker[string, uint64]),
		networkRecvTrackers: make(map[uint16]*deltatracker.DeltaTracker[string, uint64]),
		lastNetworkReadTime: make(map[uint16]map[string]time.Time),
	}
}

func TestGetDockerStatsChecksDockerVersionAfterContainerList(t *testing.T) {
	tests := []struct {
		name            string
		containerServer string
		versionServer   string
		versionBody     string
		expectedGood    bool
		expectedPodman  bool
	}{
		{
			name:           "200 with good version on first try",
			versionBody:    `{"Version":"25.0.1"}`,
			expectedGood:   true,
			expectedPodman: false,
		},
		{
			name:           "200 with old version on first try",
			versionBody:    `{"Version":"24.0.7"}`,
			expectedGood:   false,
			expectedPodman: false,
		},
		{
			name:            "podman detected from server header",
			containerServer: "Libpod/5.5.0",
			expectedGood:    true,
			expectedPodman:  true,
		},
	}

	for _, tt := range tests {
		t.Run(tt.name, func(t *testing.T) {
			requestCounts := map[string]int{}
			server := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
				requestCounts[r.URL.EscapedPath()]++
				switch r.URL.EscapedPath() {
				case "/containers/json":
					if tt.containerServer != "" {
						w.Header().Set("Server", tt.containerServer)
					}
					w.WriteHeader(http.StatusOK)
					fmt.Fprint(w, `[]`)
				case "/version":
					if tt.versionServer != "" {
						w.Header().Set("Server", tt.versionServer)
					}
					w.WriteHeader(http.StatusOK)
					fmt.Fprint(w, tt.versionBody)
				default:
					t.Fatalf("unexpected path: %s", r.URL.EscapedPath())
				}
			}))
			defer server.Close()

			dm := newDockerManagerForVersionTest(server)

			stats, err := dm.getDockerStats(defaultCacheTimeMs)
			require.NoError(t, err)
			require.NotNil(t, stats, "A successful empty snapshot must remain distinguishable from a collection failure")
			assert.Empty(t, stats)
			assert.True(t, dm.dockerVersionChecked)
			assert.Equal(t, tt.expectedGood, dm.goodDockerVersion)
			assert.Equal(t, tt.expectedPodman, dm.usingPodman)
			assert.Equal(t, 1, requestCounts["/containers/json"])
			if tt.expectedPodman {
				assert.Equal(t, 0, requestCounts["/version"])
			} else {
				assert.Equal(t, 1, requestCounts["/version"])
			}

			stats, err = dm.getDockerStats(defaultCacheTimeMs)
			require.NoError(t, err)
			require.NotNil(t, stats, "A successful empty snapshot must remain distinguishable from a collection failure")
			assert.Empty(t, stats)
			assert.Equal(t, tt.expectedGood, dm.goodDockerVersion)
			assert.Equal(t, tt.expectedPodman, dm.usingPodman)
			assert.Equal(t, 2, requestCounts["/containers/json"])
			if tt.expectedPodman {
				assert.Equal(t, 0, requestCounts["/version"])
			} else {
				assert.Equal(t, 1, requestCounts["/version"])
			}
		})
	}

}

func TestGetDockerStatsRetriesVersionCheckUntilSuccess(t *testing.T) {
	requestCounts := map[string]int{}
	versionStatuses := []int{http.StatusServiceUnavailable, http.StatusOK}
	versionBodies := []string{`"not ready"`, `{"Version":"25.1.0"}`}

	server := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		requestCounts[r.URL.EscapedPath()]++
		switch r.URL.EscapedPath() {
		case "/containers/json":
			w.WriteHeader(http.StatusOK)
			fmt.Fprint(w, `[]`)
		case "/version":
			idx := requestCounts["/version"] - 1
			if idx >= len(versionStatuses) {
				idx = len(versionStatuses) - 1
			}
			w.WriteHeader(versionStatuses[idx])
			fmt.Fprint(w, versionBodies[idx])
		default:
			t.Fatalf("unexpected path: %s", r.URL.EscapedPath())
		}
	}))
	defer server.Close()

	dm := newDockerManagerForVersionTest(server)

	stats, err := dm.getDockerStats(defaultCacheTimeMs)
	require.NoError(t, err)
	assert.Empty(t, stats)
	assert.False(t, dm.dockerVersionChecked)
	assert.False(t, dm.goodDockerVersion)
	assert.Equal(t, 1, requestCounts["/version"])

	stats, err = dm.getDockerStats(defaultCacheTimeMs)
	require.NoError(t, err)
	assert.Empty(t, stats)
	assert.True(t, dm.dockerVersionChecked)
	assert.True(t, dm.goodDockerVersion)
	assert.Equal(t, 2, requestCounts["/containers/json"])
	assert.Equal(t, 2, requestCounts["/version"])

	stats, err = dm.getDockerStats(defaultCacheTimeMs)
	require.NoError(t, err)
	assert.Empty(t, stats)
	assert.Equal(t, 3, requestCounts["/containers/json"])
	assert.Equal(t, 2, requestCounts["/version"])
}

// A failed decode must not break later decodes. Previously the reused json.Decoder
// stayed desynced after one truncated response, breaking decode until restart.
func TestDecodeRecoversFromError(t *testing.T) {
	dm := &dockerManager{}

	// truncated JSON: body reads fine, decode fails
	var bad []container.ApiInfo
	err := dm.decode(&http.Response{Body: io.NopCloser(strings.NewReader(`[{"Id":"abc`))}, &bad)
	require.Error(t, err)

	// the next decode must still succeed
	var good []container.ApiInfo
	err = dm.decode(&http.Response{Body: io.NopCloser(strings.NewReader(`[{"Id":"abcdef012345","Names":["/ok"]}]`))}, &good)
	require.NoError(t, err)
	require.Len(t, good, 1)
	assert.Equal(t, "abcdef012345", good[0].Id)
}

func TestCycleCpuDeltas(t *testing.T) {
	dm := &dockerManager{
		lastCpuContainer: map[uint16]map[string]uint64{
			30000: {"container1": 100, "container2": 200},
		},
		lastCpuSystem: map[uint16]map[string]uint64{
			30000: {"container1": 150, "container2": 250},
		},
		lastCpuReadTime: map[uint16]map[string]time.Time{
			30000: {"container1": time.Now()},
		},
	}

	cacheTimeMs := uint16(30000)

	// Verify values exist before cycling
	assert.Equal(t, uint64(100), dm.lastCpuContainer[cacheTimeMs]["container1"])
	assert.Equal(t, uint64(200), dm.lastCpuContainer[cacheTimeMs]["container2"])

	// Cycle the CPU deltas
	dm.cycleCpuDeltas(cacheTimeMs)

	// Verify values are cleared
	assert.Empty(t, dm.lastCpuContainer[cacheTimeMs])
	assert.Empty(t, dm.lastCpuSystem[cacheTimeMs])
	// lastCpuReadTime is not affected by cycleCpuDeltas
	assert.NotEmpty(t, dm.lastCpuReadTime[cacheTimeMs])
}

func TestCycleNetworkDeltas(t *testing.T) {
	// Create docker manager with tracker maps
	dm := &dockerManager{
		networkSentTrackers: make(map[uint16]*deltatracker.DeltaTracker[string, uint64]),
		networkRecvTrackers: make(map[uint16]*deltatracker.DeltaTracker[string, uint64]),
	}

	cacheTimeMs := uint16(30000)

	// Get trackers for this cache time (creates them)
	sentTracker := dm.getNetworkTracker(cacheTimeMs, true)
	recvTracker := dm.getNetworkTracker(cacheTimeMs, false)

	// Set some test data
	sentTracker.Set("test", 100)
	recvTracker.Set("test", 200)

	// This should not panic
	assert.NotPanics(t, func() {
		dm.cycleNetworkDeltasForCacheTime(cacheTimeMs)
	})

	// Verify that cycle worked by checking deltas are now zero (no previous values)
	assert.Equal(t, uint64(0), sentTracker.Delta("test"))
	assert.Equal(t, uint64(0), recvTracker.Delta("test"))
}

func TestConstants(t *testing.T) {
	// Test that constants are properly defined
	assert.Equal(t, uint16(60000), defaultCacheTimeMs)
	assert.Equal(t, uint64(5e9), maxNetworkSpeedBps)
	assert.Equal(t, 2100, dockerTimeoutMs)
}

func TestDockerStatsWithMockData(t *testing.T) {
	// Create a docker manager with initialized tracking
	dm := &dockerManager{
		lastCpuContainer:    make(map[uint16]map[string]uint64),
		lastCpuSystem:       make(map[uint16]map[string]uint64),
		lastCpuReadTime:     make(map[uint16]map[string]time.Time),
		networkSentTrackers: make(map[uint16]*deltatracker.DeltaTracker[string, uint64]),
		networkRecvTrackers: make(map[uint16]*deltatracker.DeltaTracker[string, uint64]),
		lastNetworkReadTime: make(map[uint16]map[string]time.Time),
		containerStatsMap:   make(map[string]*container.Stats),
	}

	cacheTimeMs := uint16(30000)

	// Test that initializeCpuTracking works
	dm.initializeCpuTracking(cacheTimeMs)
	assert.NotNil(t, dm.lastCpuContainer[cacheTimeMs])
	assert.NotNil(t, dm.lastCpuSystem[cacheTimeMs])

	// Test that we can set and get CPU values
	dm.setCpuCurrentValues(cacheTimeMs, "test-container", 1000, 2000)
	container, system := dm.getCpuPreviousValues(cacheTimeMs, "test-container")
	assert.Equal(t, uint64(1000), container)
	assert.Equal(t, uint64(2000), system)
}

func TestMemoryStatsEdgeCases(t *testing.T) {
	tests := []struct {
		name      string
		usage     uint64
		cache     uint64
		inactive  uint64
		isWindows bool
		expected  uint64
		hasError  bool
	}{
		{"Linux normal case", 1000, 200, 0, false, 800, false},
		{"Linux with inactive file", 1000, 0, 300, false, 700, false},
		{"Windows normal case", 0, 0, 0, true, 500, false},
		{"Linux zero usage error", 0, 0, 0, false, 0, true},
	}

	for _, tt := range tests {
		t.Run(tt.name, func(t *testing.T) {
			apiStats := &container.ApiStats{
				MemoryStats: container.MemoryStats{
					Usage: tt.usage,
					Stats: container.MemoryStatsStats{
						Cache:        tt.cache,
						InactiveFile: tt.inactive,
					},
				},
			}

			if tt.isWindows {
				apiStats.MemoryStats.PrivateWorkingSet = tt.expected
			}

			result, err := calculateMemoryUsage(apiStats, tt.isWindows)

			if tt.hasError {
				assert.Error(t, err)
			} else {
				assert.NoError(t, err)
				assert.Equal(t, tt.expected, result)
			}
		})
	}
}

func TestContainerStatsInitialization(t *testing.T) {
	stats := &container.Stats{Name: "test-container"}

	// Verify initial values
	assert.Equal(t, "test-container", stats.Name)
	assert.Equal(t, 0.0, stats.Cpu)
	assert.Equal(t, 0.0, stats.Mem)
	assert.Equal(t, time.Time{}, stats.PrevReadTime)

	// Test updating values
	testTime := time.Now()
	updateContainerStatsValues(stats, 45.67, 2097152, 1048576, 524288, testTime)

	assert.Equal(t, 45.67, stats.Cpu)
	assert.Equal(t, 2.0, stats.Mem)
	assert.Equal(t, [2]uint64{1048576, 524288}, stats.Bandwidth)
	assert.Equal(t, testTime, stats.PrevReadTime)
}

// Test with real Docker API test data
func TestCalculateMemoryUsageWithRealData(t *testing.T) {
	// Load minimal container stats from test data
	data, err := os.ReadFile("test-data/container.json")
	require.NoError(t, err)

	var apiStats container.ApiStats
	err = json.Unmarshal(data, &apiStats)
	require.NoError(t, err)

	// Test memory calculation with real data
	usedMemory, err := calculateMemoryUsage(&apiStats, false)
	require.NoError(t, err)

	// From the real data: usage - inactive_file = 507400192 - 165130240 = 342269952
	expected := uint64(507400192 - 165130240)
	assert.Equal(t, expected, usedMemory)
}

func TestCpuPercentageCalculationWithRealData(t *testing.T) {
	// Load minimal container stats from test data
	data1, err := os.ReadFile("test-data/container.json")
	require.NoError(t, err)

	data2, err := os.ReadFile("test-data/container2.json")
	require.NoError(t, err)

	var apiStats1, apiStats2 container.ApiStats
	err = json.Unmarshal(data1, &apiStats1)
	require.NoError(t, err)
	err = json.Unmarshal(data2, &apiStats2)
	require.NoError(t, err)

	// Calculate delta manually: 314891801000 - 312055276000 = 2836525000
	// System delta: 1368474900000000 - 1366399830000000 = 2075070000000
	// Expected %: (2836525000 / 2075070000000) * 100 ≈ 0.1367%
	expectedPct := float64(2836525000) / float64(2075070000000) * 100.0
	actualPct := apiStats2.CalculateCpuPercentLinux(apiStats1.CPUStats.CPUUsage.TotalUsage, apiStats1.CPUStats.SystemUsage)

	assert.InDelta(t, expectedPct, actualPct, 0.01)
}

func TestCpuPercentageHandlesCounterRollback(t *testing.T) {
	// If a stats response is processed after a newer one for the same container,
	// or an accounting counter resets, the current total can be lower than the
	// stored previous value. Unsigned subtraction wraps to ~2^64 instead of
	// going negative, so the percentage explodes, validateCpuPercentage rejects
	// the sample, and the whole collection is discarded - network stats too.
	stats := &container.ApiStats{
		CPUStats: container.CPUStats{
			CPUUsage:    container.CPUUsage{TotalUsage: 1_000_000},
			SystemUsage: 20_000_000,
		},
	}

	// Container counter went backwards.
	assert.Equal(t, 0.0, stats.CalculateCpuPercentLinux(2_000_000, 10_000_000))
	// System counter went backwards.
	assert.Equal(t, 0.0, stats.CalculateCpuPercentLinux(500_000, 30_000_000))
	// A normal forward sample is unaffected: 500000 / 10000000 * 100 = 5%.
	assert.InDelta(t, 5.0, stats.CalculateCpuPercentLinux(500_000, 10_000_000), 0.001)
}

func TestCpuPercentageWindowsHandlesCounterRollback(t *testing.T) {
	now := time.Now()
	stats := &container.ApiStats{
		Read:     now,
		NumProcs: 4,
		CPUStats: container.CPUStats{
			CPUUsage: container.CPUUsage{TotalUsage: 1_000_000},
		},
	}
	prevRead := now.Add(-time.Second)

	// Container counter went backwards.
	assert.Equal(t, 0.0, stats.CalculateCpuPercentWindows(2_000_000, prevRead))
	// A normal forward sample is unaffected.
	assert.Greater(t, stats.CalculateCpuPercentWindows(500_000, prevRead), 0.0)
}

func TestCalculateCpuPercentPodman(t *testing.T) {
	baseTime := time.Date(2026, 3, 15, 12, 0, 0, 0, time.UTC)

	tests := []struct {
		name             string
		prevCpuContainer uint64
		prevRead         time.Time
		currentUsage     uint64
		currentRead      time.Time
		onlineCPUs       uint32
		expectedPct      float64
	}{
		{
			name: "normal calculation",
			// container used 2ms of CPU over 1s with 2 CPUs → 0.1%
			prevCpuContainer: 1_000_000_000,
			prevRead:         baseTime,
			currentUsage:     1_002_000_000, // +2ms CPU time
			currentRead:      baseTime.Add(time.Second),
			onlineCPUs:       2,
			expectedPct:      0.1, // 2e6 / (1e9 * 2) * 100
		},
		{
			name:             "first run returns zero",
			prevCpuContainer: 0,
			prevRead:         baseTime,
			currentUsage:     5_000_000,
			currentRead:      baseTime.Add(time.Second),
			onlineCPUs:       4,
			expectedPct:      0.0,
		},
		{
			name:             "zero online cpus returns zero",
			prevCpuContainer: 1_000_000_000,
			prevRead:         baseTime,
			currentUsage:     1_010_000_000,
			currentRead:      baseTime.Add(time.Second),
			onlineCPUs:       0,
			expectedPct:      0.0,
		},
		{
			name:             "same read time returns zero",
			prevCpuContainer: 1_000_000_000,
			prevRead:         baseTime,
			currentUsage:     1_010_000_000,
			currentRead:      baseTime, // no elapsed time
			onlineCPUs:       2,
			expectedPct:      0.0,
		},
		{
			name:             "counter rollback returns zero",
			prevCpuContainer: 2_000_000_000,
			prevRead:         baseTime,
			currentUsage:     1_000_000_000,
			currentRead:      baseTime.Add(time.Second),
			onlineCPUs:       2,
			expectedPct:      0.0,
		},
		{
			name: "100% single cpu",
			// container consumed a full CPU-second over 1s on a 1-CPU host → 100%
			prevCpuContainer: 1_000_000_000,
			prevRead:         baseTime,
			currentUsage:     2_000_000_000, // +1s CPU time
			currentRead:      baseTime.Add(time.Second),
			onlineCPUs:       1,
			expectedPct:      100.0, // 1e9 / (1e9 * 1) * 100
		},
		{
			name: "high utilization on multi-cpu host",
			// container used 800ms on a 4-CPU host over 1s → 20%
			prevCpuContainer: 10_000_000_000,
			prevRead:         baseTime,
			currentUsage:     10_800_000_000,
			currentRead:      baseTime.Add(time.Second),
			onlineCPUs:       4,
			expectedPct:      20.0, // 800e6 / (1e9 * 4) * 100
		},
	}

	for _, tt := range tests {
		t.Run(tt.name, func(t *testing.T) {
			s := &container.ApiStats{
				Read: tt.currentRead,
				CPUStats: container.CPUStats{
					CPUUsage:   container.CPUUsage{TotalUsage: tt.currentUsage},
					OnlineCPUs: tt.onlineCPUs,
				},
			}
			got := s.CalculateCpuPercentPodman(tt.prevCpuContainer, tt.prevRead)
			assert.InDelta(t, tt.expectedPct, got, 0.001, "test %q", tt.name)
		})
	}
}

func TestUpdateContainerStatsPodmanCpuCalculation(t *testing.T) {
	// Verify that Podman containers use the time-based CPU calculation
	// when online_cpus is provided in the stats response.
	// container used 20ms CPU over 1s with 2 CPUs → 1%
	prevReadTime := time.Date(2026, 3, 15, 21, 26, 58, 0, time.UTC) // 1 second before stats read
	const prevCpuUsage = uint64(5_000_000_000)

	dm := &dockerManager{
		client: &http.Client{Transport: roundTripFunc(func(req *http.Request) (*http.Response, error) {
			switch req.URL.EscapedPath() {
			case "/containers/0123456789ab/stats":
				return &http.Response{
					StatusCode: http.StatusOK,
					Status:     "200 OK",
					Header:     make(http.Header),
					Body: io.NopCloser(strings.NewReader(`{
						"read":"2026-03-15T21:26:59Z",
						"cpu_stats":{"cpu_usage":{"total_usage":5020000000},"system_cpu_usage":9999999,"online_cpus":2},
						"memory_stats":{"usage":1048576,"stats":{"inactive_file":262144}},
						"networks":{"eth0":{"rx_bytes":0,"tx_bytes":0}}
					}`)),
					Request: req,
				}, nil
			default:
				return nil, fmt.Errorf("unexpected path: %s", req.URL.EscapedPath())
			}
		})},
		containerStatsMap: make(map[string]*container.Stats),
		usingPodman:       true,
		lastCpuContainer: map[uint16]map[string]uint64{
			defaultCacheTimeMs: {"0123456789ab": prevCpuUsage},
		},
		lastCpuSystem: map[uint16]map[string]uint64{
			defaultCacheTimeMs: {"0123456789ab": 1}, // intentionally tiny — should NOT be used
		},
		lastCpuReadTime: map[uint16]map[string]time.Time{
			defaultCacheTimeMs: {"0123456789ab": prevReadTime},
		},
		networkSentTrackers: make(map[uint16]*deltatracker.DeltaTracker[string, uint64]),
		networkRecvTrackers: make(map[uint16]*deltatracker.DeltaTracker[string, uint64]),
		lastNetworkReadTime: make(map[uint16]map[string]time.Time),
	}

	ctr := &container.ApiInfo{
		IdShort: "0123456789ab",
		Names:   []string{"/myapp"},
		Status:  "Up 5 minutes",
		Image:   "myapp:latest",
	}

	err := dm.updateContainerStats(ctr, defaultCacheTimeMs, time.Now())
	require.NoError(t, err)

	// cpu delta = 5020000000 - 5000000000 = 20000000 ns (20ms)
	// elapsed = 1s = 1000000000 ns, online_cpus = 2
	// expected = 20000000 / (1000000000 * 2) * 100 = 1.0%
	expectedCpu := 1.0
	assert.InDelta(t, expectedCpu, dm.containerStatsMap[ctr.IdShort].Cpu, 0.01)
}

func TestNetworkStatsCalculationWithRealData(t *testing.T) {
	// Create synthetic test data to avoid timing issues
	apiStats1 := &container.ApiStats{
		Networks: map[string]container.NetworkStats{
			"eth0": {TxBytes: 1000000, RxBytes: 500000},
		},
	}

	apiStats2 := &container.ApiStats{
		Networks: map[string]container.NetworkStats{
			"eth0": {TxBytes: 3000000, RxBytes: 1500000}, // 2MB sent, 1MB received increase
		},
	}

	// Create docker manager with tracker maps
	dm := &dockerManager{
		networkSentTrackers: make(map[uint16]*deltatracker.DeltaTracker[string, uint64]),
		networkRecvTrackers: make(map[uint16]*deltatracker.DeltaTracker[string, uint64]),
		lastNetworkReadTime: make(map[uint16]map[string]time.Time),
	}

	ctr := &container.ApiInfo{IdShort: "test-container"}
	cacheTimeMs := uint16(30000) // Test with 30 second cache

	// First call sets baseline (no previous read time, so rates should be 0)
	sent1, recv1 := dm.calculateNetworkStats(ctr, apiStats1, "test", cacheTimeMs)
	assert.Equal(t, uint64(0), sent1)
	assert.Equal(t, uint64(0), recv1)

	// Record read time and cycle to establish baseline for this cache time
	exactly1000msAgo := time.Now().Add(-1000 * time.Millisecond)
	dm.lastNetworkReadTime[cacheTimeMs] = map[string]time.Time{
		"test-container": exactly1000msAgo,
	}
	dm.cycleNetworkDeltasForCacheTime(cacheTimeMs)

	// Calculate expected results precisely
	deltaSent := uint64(2000000)                             // 3000000 - 1000000
	deltaRecv := uint64(1000000)                             // 1500000 - 500000
	expectedElapsedMs := uint64(1000)                        // Exactly 1000ms
	expectedSentRate := deltaSent * 1000 / expectedElapsedMs // Should be exactly 2000000
	expectedRecvRate := deltaRecv * 1000 / expectedElapsedMs // Should be exactly 1000000

	// Second call with changed data
	sent2, recv2 := dm.calculateNetworkStats(ctr, apiStats2, "test", cacheTimeMs)

	// Should be exactly the expected rates (no tolerance needed)
	assert.Equal(t, expectedSentRate, sent2)
	assert.Equal(t, expectedRecvRate, recv2)

	// Bad speed cap: set absurd delta over 1ms and expect 0 due to cap
	dm.cycleNetworkDeltasForCacheTime(cacheTimeMs)
	dm.lastNetworkReadTime[cacheTimeMs]["test-container"] = time.Now().Add(-1 * time.Millisecond)
	apiStats1.Networks["eth0"] = container.NetworkStats{TxBytes: 0, RxBytes: 0}
	apiStats2.Networks["eth0"] = container.NetworkStats{TxBytes: 10 * 1024 * 1024 * 1024, RxBytes: 0} // 10GB delta
	_, _ = dm.calculateNetworkStats(ctr, apiStats1, "test", cacheTimeMs)                              // baseline
	dm.cycleNetworkDeltasForCacheTime(cacheTimeMs)
	dm.lastNetworkReadTime[cacheTimeMs]["test-container"] = time.Now().Add(-1 * time.Millisecond)
	sent3, recv3 := dm.calculateNetworkStats(ctr, apiStats2, "test", cacheTimeMs)
	assert.Equal(t, uint64(0), sent3)
	assert.Equal(t, uint64(0), recv3)
}

func TestNetworkStatsCounterDecreaseDoesNotUnderflow(t *testing.T) {
	tests := []struct {
		name   string
		before map[string]container.NetworkStats
		after  map[string]container.NetworkStats
	}{
		{
			name:   "container restarted",
			before: map[string]container.NetworkStats{"eth0": {TxBytes: 5_000_000, RxBytes: 8_000_000}},
			after:  map[string]container.NetworkStats{"eth0": {TxBytes: 2_000, RxBytes: 3_000}},
		},
		{
			name: "interface removed",
			before: map[string]container.NetworkStats{
				"eth0": {TxBytes: 1_000_000_000, RxBytes: 2_000_000_000},
				"eth1": {TxBytes: 500_000_000, RxBytes: 500_000_000},
			},
			after: map[string]container.NetworkStats{"eth0": {TxBytes: 1_010_000_000, RxBytes: 2_010_000_000}},
		},
	}

	for _, tt := range tests {
		t.Run(tt.name, func(t *testing.T) {
			dm := &dockerManager{
				networkSentTrackers: make(map[uint16]*deltatracker.DeltaTracker[string, uint64]),
				networkRecvTrackers: make(map[uint16]*deltatracker.DeltaTracker[string, uint64]),
				lastNetworkReadTime: make(map[uint16]map[string]time.Time),
			}
			ctr := &container.ApiInfo{IdShort: "test-container"}
			cacheTimeMs := uint16(60000)
			nextCycle := func() {
				dm.cycleNetworkDeltasForCacheTime(cacheTimeMs)
				dm.lastNetworkReadTime[cacheTimeMs] = map[string]time.Time{
					"test-container": time.Now().Add(-1000 * time.Millisecond),
				}
			}

			_, _ = dm.calculateNetworkStats(ctr, &container.ApiStats{Networks: tt.before}, "test", cacheTimeMs)
			nextCycle()

			// Summed counters went down: skip this cycle rather than wrap around or report a spike
			sent, recv := dm.calculateNetworkStats(ctr, &container.ApiStats{Networks: tt.after}, "test", cacheTimeMs)
			assert.Equal(t, uint64(0), sent)
			assert.Equal(t, uint64(0), recv)

			// Next cycle measures from the new baseline
			nextCycle()
			grown := make(map[string]container.NetworkStats, len(tt.after))
			for name, v := range tt.after {
				grown[name] = container.NetworkStats{TxBytes: v.TxBytes + 1_000, RxBytes: v.RxBytes + 2_000}
			}
			sent, recv = dm.calculateNetworkStats(ctr, &container.ApiStats{Networks: grown}, "test", cacheTimeMs)
			assert.InDelta(t, 1_000, sent, 10)
			assert.InDelta(t, 2_000, recv, 20)
		})
	}
}

func TestContainerStatsEndToEndWithRealData(t *testing.T) {
	// Load minimal container stats
	data, err := os.ReadFile("test-data/container.json")
	require.NoError(t, err)

	var apiStats container.ApiStats
	err = json.Unmarshal(data, &apiStats)
	require.NoError(t, err)

	// Create a docker manager with proper initialization
	dm := &dockerManager{
		lastCpuContainer:    make(map[uint16]map[string]uint64),
		lastCpuSystem:       make(map[uint16]map[string]uint64),
		lastCpuReadTime:     make(map[uint16]map[string]time.Time),
		networkSentTrackers: make(map[uint16]*deltatracker.DeltaTracker[string, uint64]),
		networkRecvTrackers: make(map[uint16]*deltatracker.DeltaTracker[string, uint64]),
		lastNetworkReadTime: make(map[uint16]map[string]time.Time),
		containerStatsMap:   make(map[string]*container.Stats),
	}

	// Initialize CPU tracking
	cacheTimeMs := uint16(30000)
	dm.initializeCpuTracking(cacheTimeMs)

	// Create container info
	ctr := &container.ApiInfo{
		IdShort: "abc123",
	}

	// Initialize container stats
	stats := &container.Stats{Name: "jellyfin"}
	dm.containerStatsMap[ctr.IdShort] = stats

	// Test individual components that we can verify
	usedMemory, memErr := calculateMemoryUsage(&apiStats, false)
	assert.NoError(t, memErr)
	assert.Greater(t, usedMemory, uint64(0))

	// Test CPU percentage validation
	cpuPct := 85.5
	err = validateCpuPercentage(cpuPct, "jellyfin")
	assert.NoError(t, err)

	err = validateCpuPercentage(150.0, "jellyfin")
	assert.Error(t, err)

	// Test stats value updates
	testStats := &container.Stats{}
	testTime := time.Now()
	updateContainerStatsValues(testStats, cpuPct, usedMemory, 1000000, 500000, testTime)

	assert.Equal(t, cpuPct, testStats.Cpu)
	assert.Equal(t, utils.BytesToMegabytes(float64(usedMemory)), testStats.Mem)
	assert.Equal(t, [2]uint64{1000000, 500000}, testStats.Bandwidth)
	assert.Equal(t, testTime, testStats.PrevReadTime)
}

func TestGetLogsDetectsMultiplexedWithoutContentType(t *testing.T) {
	// Docker multiplexed frame: [stream][0,0,0][len(4 bytes BE)][payload]
	frame := []byte{
		0x01, 0x00, 0x00, 0x00, 0x00, 0x00, 0x00, 0x05,
		'H', 'e', 'l', 'l', 'o',
	}
	rt := &recordingRoundTripper{
		statusCode: 200,
		body:       string(frame),
		// Intentionally omit content type to simulate Podman behavior.
	}
	dm := &dockerManager{
		client: &http.Client{Transport: rt},
	}

	logs, err := dm.getLogs(context.Background(), "abcdef123456")
	require.NoError(t, err)
	assert.Equal(t, "Hello", logs)
}

func TestGetLogsDoesNotMisclassifyRawStreamAsMultiplexed(t *testing.T) {
	// Starts with 0x01, but doesn't match Docker frame signature (reserved bytes aren't all zero).
	raw := []byte{0x01, 0x02, 0x03, 0x04, 'r', 'a', 'w'}
	rt := &recordingRoundTripper{
		statusCode: 200,
		body:       string(raw),
	}
	dm := &dockerManager{
		client: &http.Client{Transport: rt},
	}

	logs, err := dm.getLogs(context.Background(), "abcdef123456")
	require.NoError(t, err)
	assert.Equal(t, raw, []byte(logs))
}

func TestEdgeCasesWithRealData(t *testing.T) {
	// Test with minimal container stats
	minimalStats := &container.ApiStats{
		CPUStats: container.CPUStats{
			CPUUsage:    container.CPUUsage{TotalUsage: 1000},
			SystemUsage: 50000,
		},
		MemoryStats: container.MemoryStats{
			Usage: 1000000,
			Stats: container.MemoryStatsStats{
				Cache:        0,
				InactiveFile: 0,
			},
		},
		Networks: map[string]container.NetworkStats{
			"eth0": {TxBytes: 1000, RxBytes: 500},
		},
	}

	// Test memory calculation with zero cache/inactive
	usedMemory, err := calculateMemoryUsage(minimalStats, false)
	assert.NoError(t, err)
	assert.Equal(t, uint64(1000000), usedMemory) // Should equal usage when no cache

	// Test CPU percentage calculation
	cpuPct := minimalStats.CalculateCpuPercentLinux(0, 0) // First run
	assert.Equal(t, 0.0, cpuPct)

	// Test with Windows data
	minimalStats.MemoryStats.PrivateWorkingSet = 800000
	usedMemory, err = calculateMemoryUsage(minimalStats, true)
	assert.NoError(t, err)
	assert.Equal(t, uint64(800000), usedMemory)
}

func TestDockerStatsWorkflow(t *testing.T) {
	// Test the complete workflow that can be tested without HTTP calls
	dm := &dockerManager{
		lastCpuContainer:    make(map[uint16]map[string]uint64),
		lastCpuSystem:       make(map[uint16]map[string]uint64),
		networkSentTrackers: make(map[uint16]*deltatracker.DeltaTracker[string, uint64]),
		networkRecvTrackers: make(map[uint16]*deltatracker.DeltaTracker[string, uint64]),
		lastNetworkReadTime: make(map[uint16]map[string]time.Time),
		containerStatsMap:   make(map[string]*container.Stats),
	}

	cacheTimeMs := uint16(30000)

	// Test CPU tracking workflow
	dm.initializeCpuTracking(cacheTimeMs)
	assert.NotNil(t, dm.lastCpuContainer[cacheTimeMs])

	// Test setting and getting CPU values
	dm.setCpuCurrentValues(cacheTimeMs, "test-container", 1000, 50000)
	containerVal, systemVal := dm.getCpuPreviousValues(cacheTimeMs, "test-container")
	assert.Equal(t, uint64(1000), containerVal)
	assert.Equal(t, uint64(50000), systemVal)

	// Test network tracking workflow (multi-interface summation)
	sentTracker := dm.getNetworkTracker(cacheTimeMs, true)
	recvTracker := dm.getNetworkTracker(cacheTimeMs, false)

	// Simulate two interfaces summed by setting combined totals
	sentTracker.Set("test-container", 1000+2000)
	recvTracker.Set("test-container", 500+700)

	deltaSent := sentTracker.Delta("test-container")
	deltaRecv := recvTracker.Delta("test-container")
	assert.Equal(t, uint64(0), deltaSent) // No previous value
	assert.Equal(t, uint64(0), deltaRecv)

	// Cycle and test again
	dm.cycleNetworkDeltasForCacheTime(cacheTimeMs)

	// Increase each interface total (combined totals go up by 1500 and 800)
	sentTracker.Set("test-container", (1000+2000)+1500)
	recvTracker.Set("test-container", (500+700)+800)

	deltaSent = sentTracker.Delta("test-container")
	deltaRecv = recvTracker.Delta("test-container")
	assert.Equal(t, uint64(1500), deltaSent)
	assert.Equal(t, uint64(800), deltaRecv)
}

func TestNetworkRateCalculationFormula(t *testing.T) {
	// Test the exact formula used in calculateNetworkStats
	testCases := []struct {
		name         string
		deltaBytes   uint64
		elapsedMs    uint64
		expectedRate uint64
	}{
		{"1MB over 1 second", 1000000, 1000, 1000000},
		{"2MB over 1 second", 2000000, 1000, 2000000},
		{"1MB over 2 seconds", 1000000, 2000, 500000},
		{"500KB over 500ms", 500000, 500, 1000000},
	}

	for _, tc := range testCases {
		t.Run(tc.name, func(t *testing.T) {
			// This is the exact formula from calculateNetworkStats
			actualRate := tc.deltaBytes * 1000 / tc.elapsedMs
			assert.Equal(t, tc.expectedRate, actualRate,
				"Rate calculation should be exact: %d bytes * 1000 / %d ms = %d",
				tc.deltaBytes, tc.elapsedMs, tc.expectedRate)
		})
	}
}

func TestGetHostInfo(t *testing.T) {
	data, err := os.ReadFile("test-data/system_info.json")
	require.NoError(t, err)

	var info container.HostInfo
	err = json.Unmarshal(data, &info)
	require.NoError(t, err)

	assert.Equal(t, "6.8.0-31-generic", info.KernelVersion)
	assert.Equal(t, "Ubuntu 24.04 LTS", info.OperatingSystem)
	// assert.Equal(t, "24.04", info.OSVersion)
	// assert.Equal(t, "linux", info.OSType)
	// assert.Equal(t, "x86_64", info.Architecture)
	assert.EqualValues(t, 4, info.NCPU)
	assert.EqualValues(t, 2095882240, info.MemTotal)
	// assert.Equal(t, "27.0.1", info.ServerVersion)
}

func TestDeltaTrackerCacheTimeIsolation(t *testing.T) {
	// Test that different cache times have separate DeltaTracker instances
	dm := &dockerManager{
		networkSentTrackers: make(map[uint16]*deltatracker.DeltaTracker[string, uint64]),
		networkRecvTrackers: make(map[uint16]*deltatracker.DeltaTracker[string, uint64]),
	}

	ctr := &container.ApiInfo{IdShort: "web-server"}
	cacheTime1 := uint16(30000)
	cacheTime2 := uint16(60000)

	// Get trackers for different cache times (creates separate instances)
	sentTracker1 := dm.getNetworkTracker(cacheTime1, true)
	recvTracker1 := dm.getNetworkTracker(cacheTime1, false)

	sentTracker2 := dm.getNetworkTracker(cacheTime2, true)
	recvTracker2 := dm.getNetworkTracker(cacheTime2, false)

	// Verify they are different instances
	assert.NotSame(t, sentTracker1, sentTracker2)
	assert.NotSame(t, recvTracker1, recvTracker2)

	// Set values for cache time 1
	sentTracker1.Set(ctr.IdShort, 1000000)
	recvTracker1.Set(ctr.IdShort, 500000)

	// Set values for cache time 2
	sentTracker2.Set(ctr.IdShort, 2000000)
	recvTracker2.Set(ctr.IdShort, 1000000)

	// Verify they don't interfere (both should return 0 since no previous values)
	assert.Equal(t, uint64(0), sentTracker1.Delta(ctr.IdShort))
	assert.Equal(t, uint64(0), recvTracker1.Delta(ctr.IdShort))
	assert.Equal(t, uint64(0), sentTracker2.Delta(ctr.IdShort))
	assert.Equal(t, uint64(0), recvTracker2.Delta(ctr.IdShort))

	// Cycle cache time 1 trackers
	dm.cycleNetworkDeltasForCacheTime(cacheTime1)

	// Set new values for cache time 1
	sentTracker1.Set(ctr.IdShort, 3000000) // 2MB increase
	recvTracker1.Set(ctr.IdShort, 1500000) // 1MB increase

	// Cache time 1 should show deltas, cache time 2 should still be 0
	assert.Equal(t, uint64(2000000), sentTracker1.Delta(ctr.IdShort))
	assert.Equal(t, uint64(1000000), recvTracker1.Delta(ctr.IdShort))
	assert.Equal(t, uint64(0), sentTracker2.Delta(ctr.IdShort)) // Unaffected
	assert.Equal(t, uint64(0), recvTracker2.Delta(ctr.IdShort)) // Unaffected

	// Cycle cache time 2 and verify it works independently
	dm.cycleNetworkDeltasForCacheTime(cacheTime2)
	sentTracker2.Set(ctr.IdShort, 2500000) // 0.5MB increase
	recvTracker2.Set(ctr.IdShort, 1200000) // 0.2MB increase

	assert.Equal(t, uint64(500000), sentTracker2.Delta(ctr.IdShort))
	assert.Equal(t, uint64(200000), recvTracker2.Delta(ctr.IdShort))
}

func TestParseDockerStatus(t *testing.T) {
	tests := []struct {
		name           string
		input          string
		expectedStatus string
		expectedHealth container.DockerHealth
	}{
		{
			name:           "status with About an removed",
			input:          "Up About an hour (healthy)",
			expectedStatus: "Up an hour",
			expectedHealth: container.DockerHealthHealthy,
		},
		{
			name:           "status without About an unchanged",
			input:          "Up 2 hours (healthy)",
			expectedStatus: "Up 2 hours",
			expectedHealth: container.DockerHealthHealthy,
		},
		{
			name:           "status with About and no parentheses",
			input:          "Up About an hour",
			expectedStatus: "Up an hour",
			expectedHealth: container.DockerHealthNone,
		},
		{
			name:           "status without parentheses",
			input:          "Created",
			expectedStatus: "Created",
			expectedHealth: container.DockerHealthNone,
		},
		{
			name:           "empty status",
			input:          "",
			expectedStatus: "",
			expectedHealth: container.DockerHealthNone,
		},
		{
			name:           "status health with health: prefix",
			input:          "Up 5 minutes (health: starting)",
			expectedStatus: "Up 5 minutes",
			expectedHealth: container.DockerHealthStarting,
		},
		{
			name:           "status health with health status: prefix",
			input:          "Up 10 minutes (health status: unhealthy)",
			expectedStatus: "Up 10 minutes",
			expectedHealth: container.DockerHealthUnhealthy,
		},
	}

	for _, tt := range tests {
		t.Run(tt.name, func(t *testing.T) {
			status, health := parseDockerStatus(tt.input)
			assert.Equal(t, tt.expectedStatus, status)
			assert.Equal(t, tt.expectedHealth, health)
		})
	}
}

func TestParseDockerHealthStatus(t *testing.T) {
	tests := []struct {
		input          string
		expectedHealth container.DockerHealth
		expectedOk     bool
	}{
		{"healthy", container.DockerHealthHealthy, true},
		{"unhealthy", container.DockerHealthUnhealthy, true},
		{"starting", container.DockerHealthStarting, true},
		{"none", container.DockerHealthNone, true},
		{" Healthy ", container.DockerHealthHealthy, true},
		{"unknown", container.DockerHealthNone, false},
		{"", container.DockerHealthNone, false},
	}
	for _, tt := range tests {
		t.Run(tt.input, func(t *testing.T) {
			health, ok := parseDockerHealthStatus(tt.input)
			assert.Equal(t, tt.expectedHealth, health)
			assert.Equal(t, tt.expectedOk, ok)
		})
	}
}

func TestUpdateContainerStatsUsesPodmanInspectHealthFallback(t *testing.T) {
	var requestedPaths []string
	dm := &dockerManager{
		client: &http.Client{Transport: roundTripFunc(func(req *http.Request) (*http.Response, error) {
			requestedPaths = append(requestedPaths, req.URL.EscapedPath())
			switch req.URL.EscapedPath() {
			case "/containers/0123456789ab/stats":
				return &http.Response{
					StatusCode: http.StatusOK,
					Status:     "200 OK",
					Header:     make(http.Header),
					Body: io.NopCloser(strings.NewReader(`{
						"read":"2026-03-15T21:26:59Z",
						"cpu_stats":{"cpu_usage":{"total_usage":1000},"system_cpu_usage":2000},
						"memory_stats":{"usage":1048576,"stats":{"inactive_file":262144}},
						"networks":{"eth0":{"rx_bytes":0,"tx_bytes":0}}
					}`)),
					Request: req,
				}, nil
			case "/containers/0123456789ab/json":
				return &http.Response{
					StatusCode: http.StatusOK,
					Status:     "200 OK",
					Header:     make(http.Header),
					Body:       io.NopCloser(strings.NewReader(`{"State":{"Health":{"Status":"healthy"}}}`)),
					Request:    req,
				}, nil
			default:
				return nil, fmt.Errorf("unexpected path: %s", req.URL.EscapedPath())
			}
		})},
		containerStatsMap:   make(map[string]*container.Stats),
		usingPodman:         true,
		lastCpuContainer:    make(map[uint16]map[string]uint64),
		lastCpuSystem:       make(map[uint16]map[string]uint64),
		lastCpuReadTime:     make(map[uint16]map[string]time.Time),
		networkSentTrackers: make(map[uint16]*deltatracker.DeltaTracker[string, uint64]),
		networkRecvTrackers: make(map[uint16]*deltatracker.DeltaTracker[string, uint64]),
		lastNetworkReadTime: make(map[uint16]map[string]time.Time),
	}

	ctr := &container.ApiInfo{
		IdShort: "0123456789ab",
		Names:   []string{"/beszel"},
		Status:  "Up 2 minutes",
		Image:   "beszel:latest",
	}

	err := dm.updateContainerStats(ctr, defaultCacheTimeMs, time.Now())
	require.NoError(t, err)
	assert.Equal(t, []string{"/containers/0123456789ab/stats", "/containers/0123456789ab/json"}, requestedPaths)
	assert.Equal(t, container.DockerHealthHealthy, dm.containerStatsMap[ctr.IdShort].Health)
	assert.Equal(t, "Up 2 minutes", dm.containerStatsMap[ctr.IdShort].Status)
}

func TestConstantsAndUtilityFunctions(t *testing.T) {
	// Test constants are properly defined
	assert.Equal(t, uint16(60000), defaultCacheTimeMs)
	assert.Equal(t, uint64(5e9), maxNetworkSpeedBps)
	assert.Equal(t, 2100, dockerTimeoutMs)
	assert.Equal(t, uint32(1024*1024), uint32(maxLogFrameSize)) // 1MB
	assert.Equal(t, 5*1024*1024, maxTotalLogSize)               // 5MB

	// Test utility functions
	assert.Equal(t, 1.5, utils.TwoDecimals(1.499))
	assert.Equal(t, 1.5, utils.TwoDecimals(1.5))
	assert.Equal(t, 1.5, utils.TwoDecimals(1.501))

	assert.Equal(t, 1.0, utils.BytesToMegabytes(1048576)) // 1 MB
	assert.Equal(t, 0.5, utils.BytesToMegabytes(524288))  // 512 KB
	assert.Equal(t, 0.0, utils.BytesToMegabytes(0))
}

func TestDecodeDockerLogStream(t *testing.T) {
	tests := []struct {
		name        string
		input       []byte
		expected    string
		expectError bool
		multiplexed bool
	}{
		{
			name: "simple log entry",
			input: []byte{
				// Frame 1: stdout, 11 bytes
				0x01, 0x00, 0x00, 0x00, 0x00, 0x00, 0x00, 0x0B,
				'H', 'e', 'l', 'l', 'o', ' ', 'W', 'o', 'r', 'l', 'd',
			},
			expected:    "Hello World",
			expectError: false,
			multiplexed: true,
		},
		{
			name: "multiple frames",
			input: []byte{
				// Frame 1: stdout, 5 bytes
				0x01, 0x00, 0x00, 0x00, 0x00, 0x00, 0x00, 0x05,
				'H', 'e', 'l', 'l', 'o',
				// Frame 2: stdout, 5 bytes
				0x01, 0x00, 0x00, 0x00, 0x00, 0x00, 0x00, 0x05,
				'W', 'o', 'r', 'l', 'd',
			},
			expected:    "HelloWorld",
			expectError: false,
			multiplexed: true,
		},
		{
			name: "zero length frame",
			input: []byte{
				// Frame 1: stdout, 0 bytes
				0x01, 0x00, 0x00, 0x00, 0x00, 0x00, 0x00, 0x00,
				// Frame 2: stdout, 5 bytes
				0x01, 0x00, 0x00, 0x00, 0x00, 0x00, 0x00, 0x05,
				'H', 'e', 'l', 'l', 'o',
			},
			expected:    "Hello",
			expectError: false,
			multiplexed: true,
		},
		{
			name:        "empty input",
			input:       []byte{},
			expected:    "",
			expectError: false,
			multiplexed: true,
		},
		{
			name:        "raw stream (not multiplexed)",
			input:       []byte("raw log content"),
			expected:    "raw log content",
			multiplexed: false,
		},
	}

	for _, tt := range tests {
		t.Run(tt.name, func(t *testing.T) {
			reader := bytes.NewReader(tt.input)
			var builder strings.Builder
			err := decodeDockerLogStream(reader, &builder, tt.multiplexed)

			if tt.expectError {
				assert.Error(t, err)
			} else {
				assert.NoError(t, err)
				assert.Equal(t, tt.expected, builder.String())
			}
		})
	}
}

func TestDecodeDockerLogStreamMemoryProtection(t *testing.T) {
	t.Run("excessively large frame should error", func(t *testing.T) {
		// Create a frame with size exceeding maxLogFrameSize
		excessiveSize := uint32(maxLogFrameSize + 1)
		input := []byte{
			// Frame header with excessive size
			0x01, 0x00, 0x00, 0x00,
			byte(excessiveSize >> 24), byte(excessiveSize >> 16), byte(excessiveSize >> 8), byte(excessiveSize),
		}

		reader := bytes.NewReader(input)
		var builder strings.Builder
		err := decodeDockerLogStream(reader, &builder, true)

		assert.Error(t, err)
		assert.Contains(t, err.Error(), "log frame size")
		assert.Contains(t, err.Error(), "exceeds maximum")
	})

	t.Run("total size limit should truncate", func(t *testing.T) {
		// Create frames that exceed maxTotalLogSize (5MB)
		// Use frames within maxLogFrameSize (1MB) to avoid single-frame rejection
		frameSize := uint32(800 * 1024) // 800KB per frame
		var input []byte

		// Frames 1-6: 800KB each (total 4.8MB - within 5MB limit)
		for i := 0; i < 6; i++ {
			char := byte('A' + i)
			frameHeader := []byte{
				0x01, 0x00, 0x00, 0x00,
				byte(frameSize >> 24), byte(frameSize >> 16), byte(frameSize >> 8), byte(frameSize),
			}
			input = append(input, frameHeader...)
			input = append(input, bytes.Repeat([]byte{char}, int(frameSize))...)
		}

		// Frame 7: 800KB (would bring total to 5.6MB, exceeding 5MB limit - should be truncated)
		frame7Header := []byte{
			0x01, 0x00, 0x00, 0x00,
			byte(frameSize >> 24), byte(frameSize >> 16), byte(frameSize >> 8), byte(frameSize),
		}
		input = append(input, frame7Header...)
		input = append(input, bytes.Repeat([]byte{'Z'}, int(frameSize))...)

		reader := bytes.NewReader(input)
		var builder strings.Builder
		err := decodeDockerLogStream(reader, &builder, true)

		// Should complete without error (graceful truncation)
		assert.NoError(t, err)
		// Should have read 6 frames (4.8MB total, stopping before 7th would exceed 5MB limit)
		expectedSize := int(frameSize) * 6
		assert.Equal(t, expectedSize, builder.Len())
		// Should contain A-F but not Z
		result := builder.String()
		assert.Contains(t, result, "A")
		assert.Contains(t, result, "F")
		assert.NotContains(t, result, "Z")
	})
}

func TestShouldExcludeContainer(t *testing.T) {
	tests := []struct {
		name          string
		containerName string
		patterns      []string
		expected      bool
	}{
		{
			name:          "empty patterns excludes nothing",
			containerName: "any-container",
			patterns:      []string{},
			expected:      false,
		},
		{
			name:          "exact match - excluded",
			containerName: "test-web",
			patterns:      []string{"test-web", "test-api"},
			expected:      true,
		},
		{
			name:          "exact match - not excluded",
			containerName: "prod-web",
			patterns:      []string{"test-web", "test-api"},
			expected:      false,
		},
		{
			name:          "wildcard prefix match - excluded",
			containerName: "test-web",
			patterns:      []string{"test-*"},
			expected:      true,
		},
		{
			name:          "wildcard prefix match - not excluded",
			containerName: "prod-web",
			patterns:      []string{"test-*"},
			expected:      false,
		},
		{
			name:          "wildcard suffix match - excluded",
			containerName: "myapp-staging",
			patterns:      []string{"*-staging"},
			expected:      true,
		},
		{
			name:          "wildcard suffix match - not excluded",
			containerName: "myapp-prod",
			patterns:      []string{"*-staging"},
			expected:      false,
		},
		{
			name:          "wildcard both sides match - excluded",
			containerName: "test-myapp-staging",
			patterns:      []string{"*-myapp-*"},
			expected:      true,
		},
		{
			name:          "wildcard both sides match - not excluded",
			containerName: "prod-yourapp-live",
			patterns:      []string{"*-myapp-*"},
			expected:      false,
		},
		{
			name:          "multiple patterns - matches first",
			containerName: "test-container",
			patterns:      []string{"test-*", "*-staging"},
			expected:      true,
		},
		{
			name:          "multiple patterns - matches second",
			containerName: "myapp-staging",
			patterns:      []string{"test-*", "*-staging"},
			expected:      true,
		},
		{
			name:          "multiple patterns - no match",
			containerName: "prod-web",
			patterns:      []string{"test-*", "*-staging"},
			expected:      false,
		},
		{
			name:          "mixed exact and wildcard - exact match",
			containerName: "temp-container",
			patterns:      []string{"temp-container", "test-*"},
			expected:      true,
		},
		{
			name:          "mixed exact and wildcard - wildcard match",
			containerName: "test-web",
			patterns:      []string{"temp-container", "test-*"},
			expected:      true,
		},
	}

	for _, tt := range tests {
		t.Run(tt.name, func(t *testing.T) {
			dm := &dockerManager{
				excludeContainers: tt.patterns,
			}
			result := dm.shouldExcludeContainer(tt.containerName)
			assert.Equal(t, tt.expected, result)
		})
	}
}

func TestAnsiEscapePattern(t *testing.T) {
	tests := []struct {
		name     string
		input    string
		expected string
	}{
		{
			name:     "no ANSI codes",
			input:    "Hello, World!",
			expected: "Hello, World!",
		},
		{
			name:     "simple color code",
			input:    "\x1b[34mINFO\x1b[0m client mode",
			expected: "INFO client mode",
		},
		{
			name:     "multiple color codes",
			input:    "\x1b[31mERROR\x1b[0m: \x1b[33mWarning\x1b[0m message",
			expected: "ERROR: Warning message",
		},
		{
			name:     "bold and color",
			input:    "\x1b[1;32mSUCCESS\x1b[0m",
			expected: "SUCCESS",
		},
		{
			name:     "cursor movement codes",
			input:    "Line 1\x1b[KLine 2",
			expected: "Line 1Line 2",
		},
		{
			name:     "256 color code",
			input:    "\x1b[38;5;196mRed text\x1b[0m",
			expected: "Red text",
		},
		{
			name:     "RGB/truecolor code",
			input:    "\x1b[38;2;255;0;0mRed text\x1b[0m",
			expected: "Red text",
		},
		{
			name:     "mixed content with newlines",
			input:    "\x1b[34m2024-01-01 12:00:00\x1b[0m INFO Starting\n\x1b[31m2024-01-01 12:00:01\x1b[0m ERROR Failed",
			expected: "2024-01-01 12:00:00 INFO Starting\n2024-01-01 12:00:01 ERROR Failed",
		},
	}

	for _, tt := range tests {
		t.Run(tt.name, func(t *testing.T) {
			result := ansiEscapePattern.ReplaceAllString(tt.input, "")
			assert.Equal(t, tt.expected, result)
		})
	}
}

func TestConvertContainerPortsToString(t *testing.T) {
	type port = struct {
		PublicPort uint16
		IP         string
	}
	tests := []struct {
		name     string
		ports    []port
		expected string
	}{
		{
			name:     "empty ports",
			ports:    nil,
			expected: "",
		},
		{
			name: "single port",
			ports: []port{
				{PublicPort: 80, IP: "0.0.0.0"},
			},
			expected: "80",
		},
		{
			name: "single port with non-default IP",
			ports: []port{
				{PublicPort: 80, IP: "1.2.3.4"},
			},
			expected: "1.2.3.4:80",
		},
		{
			name: "ipv6 default ip",
			ports: []port{
				{PublicPort: 80, IP: "::"},
			},
			expected: "80",
		},
		{
			name: "zero PublicPort is skipped",
			ports: []port{
				{PublicPort: 0, IP: "0.0.0.0"},
				{PublicPort: 80, IP: "0.0.0.0"},
			},
			expected: "80",
		},
		{
			name: "ports sorted ascending by PublicPort",
			ports: []port{
				{PublicPort: 443, IP: "0.0.0.0"},
				{PublicPort: 80, IP: "0.0.0.0"},
				{PublicPort: 8080, IP: "0.0.0.0"},
			},
			expected: "80, 443, 8080",
		},
		{
			name: "duplicates are deduplicated",
			ports: []port{
				{PublicPort: 80, IP: "0.0.0.0"},
				{PublicPort: 80, IP: "0.0.0.0"},
				{PublicPort: 443, IP: "0.0.0.0"},
			},
			expected: "80, 443",
		},
		{
			name: "ipv4 and ipv6 wildcard bindings are deduplicated",
			ports: []port{
				{PublicPort: 80, IP: "0.0.0.0"},
				{PublicPort: 80, IP: "::"},
			},
			expected: "80",
		},
		{
			name: "multiple ports with different IPs",
			ports: []port{
				{PublicPort: 80, IP: "0.0.0.0"},
				{PublicPort: 443, IP: "1.2.3.4"},
			},
			expected: "80, 1.2.3.4:443",
		},
		{
			name: "same port bound to multiple IPs shows all entries",
			ports: []port{
				{PublicPort: 65533, IP: "172.16.151.72"},
				{PublicPort: 65533, IP: "172.16.156.25"},
			},
			expected: "172.16.151.72:65533, 172.16.156.25:65533",
		},
		{
			name: "same port bound to IPv4 and IPv6",
			ports: []port{
				{PublicPort: 65534, IP: "172.16.151.72"},
				{PublicPort: 65534, IP: "fd04:38e2:98c6:3fd::72"},
			},
			expected: "172.16.151.72:65534, fd04:38e2:98c6:3fd::72:65534",
		},
		{
			name: "ports slice is nilled after call",
			ports: []port{
				{PublicPort: 8080, IP: "0.0.0.0"},
			},
			expected: "8080",
		},
	}

	for _, tt := range tests {
		t.Run(tt.name, func(t *testing.T) {
			ctr := &container.ApiInfo{}
			for _, p := range tt.ports {
				ctr.Ports = append(ctr.Ports, struct {
					PublicPort uint16
					IP         string
				}{PublicPort: p.PublicPort, IP: p.IP})
			}
			result := convertContainerPortsToString(ctr)
			assert.Equal(t, tt.expected, result)
			// Ports slice must be cleared to prevent bleed-over into the next response
			assert.Nil(t, ctr.Ports, "ctr.Ports should be nil after formatContainerPorts")
		})
	}
}

func TestGetDockerStatsStoppedContainersOptIn(t *testing.T) {
	var mu sync.Mutex
	var listQuery string
	var statsPaths []string
	server := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		path := r.URL.EscapedPath()
		mu.Lock()
		defer mu.Unlock()
		switch {
		case path == "/containers/json":
			listQuery = r.URL.RawQuery
			if r.URL.Query().Get("all") == "1" {
				fmt.Fprint(w, `[
					{"Id":"aaaaaaaaaaaa1111","Names":["/web"],"Image":"web:1","State":"running","Status":"Up 3 days"},
					{"Id":"bbbbbbbbbbbb2222","Names":["/job"],"Image":"job:1","State":"exited","Status":"Exited (1) 2 hours ago"}
				]`)
				return
			}
			fmt.Fprint(w, `[{"Id":"aaaaaaaaaaaa1111","Names":["/web"],"Image":"web:1","State":"running","Status":"Up 3 days"}]`)
		case strings.HasPrefix(path, "/containers/") && strings.HasSuffix(path, "/stats"):
			statsPaths = append(statsPaths, path)
			fmt.Fprint(w, `{"memory_stats":{"usage":1048576}}`)
		default:
			t.Errorf("unexpected path: %s", path)
		}
	}))
	defer server.Close()

	statusByName := func(stats []*container.Stats) map[string]string {
		out := make(map[string]string, len(stats))
		for _, s := range stats {
			out[s.Name] = s.Status
		}
		return out
	}

	t.Run("default lists running containers only", func(t *testing.T) {
		listQuery, statsPaths = "", nil
		dm := newDockerManagerForVersionTest(server)
		dm.dockerVersionChecked = true
		dm.imageUpdatesDisabled = true

		stats, err := dm.getDockerStats(defaultCacheTimeMs)
		require.NoError(t, err)
		assert.Empty(t, listQuery)
		assert.Equal(t, map[string]string{"web": "Up 3 days"}, statusByName(stats))
	})

	t.Run("opt-in lists stopped containers without fetching their stats", func(t *testing.T) {
		listQuery, statsPaths = "", nil
		dm := newDockerManagerForVersionTest(server)
		dm.dockerVersionChecked = true
		dm.imageUpdatesDisabled = true
		dm.includeStopped = true

		stats, err := dm.getDockerStats(defaultCacheTimeMs)
		require.NoError(t, err)
		assert.Equal(t, "all=1", listQuery)
		assert.Equal(t, map[string]string{"web": "Up 3 days", "job": "Exited (1) 2 hours ago"}, statusByName(stats))
		assert.Equal(t, []string{"/containers/aaaaaaaaaaaa/stats"}, statsPaths)
	})
}
