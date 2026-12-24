//go:build testing && linux

package agent

import (
	"bytes"
	"errors"
	"log/slog"
	"os"
	"path/filepath"
	"strings"
	"testing"
	"time"

	"github.com/stretchr/testify/assert"
	"github.com/stretchr/testify/require"
)

// captureSlog routes slog output into a buffer for the duration of the test.
func captureSlog(t *testing.T) *bytes.Buffer {
	t.Helper()
	var logs bytes.Buffer
	previous := slog.Default()
	slog.SetDefault(slog.New(slog.NewTextHandler(&logs, nil)))
	t.Cleanup(func() { slog.SetDefault(previous) })
	return &logs
}

// stubSmartctlDetection makes NewSmartManager see a host without smartctl.
func stubSmartctlDetection(t *testing.T) {
	t.Helper()
	original := detectSmartctl
	detectSmartctl = func() (string, error) {
		return "", errors.New("executable file not found in $PATH")
	}
	t.Cleanup(func() { detectSmartctl = original })
}

// A temp cleaner can delete the smartctl extracted on Windows while the agent runs.
func TestRunSmartctlDetectsDeletedSmartctlAgain(t *testing.T) {
	path := filepath.Join(t.TempDir(), "smartctl")
	original := detectSmartctl
	detectSmartctl = func() (string, error) {
		return path, os.WriteFile(path, []byte("#!/bin/sh\necho restored\n"), 0o755)
	}
	t.Cleanup(func() { detectSmartctl = original })

	sm := &SmartManager{smartctlPath: path} // the file doesn't exist yet
	output, _, err := sm.runSmartctl(5 * time.Second)
	require.NoError(t, err)
	assert.Equal(t, "restored\n", string(output))
}

// When smartctl is missing but sysfs exposes eMMC/mdraid devices, the manager
// degrades to sysfs-only collection and logs why at the default level (#2736).
func TestNewSmartManagerLogsSysfsOnlyWithoutSmartctl(t *testing.T) {
	logs := captureSlog(t)
	stubSmartctlDetection(t)

	original := scanSysfsDevices
	scanSysfsDevices = func() []smartDevice {
		return []smartDevice{{name: "/dev/md0", dtype: "mdraid"}}
	}
	t.Cleanup(func() { scanSysfsDevices = original })

	sm, err := NewSmartManager()
	require.NoError(t, err)
	require.NotNil(t, sm)
	assert.Empty(t, sm.smartctlPath)
	assertSmartctlMissingLogged(t, logs.String(), `collecting="eMMC/mdraid only"`)
}

// With neither smartctl nor sysfs devices the manager still fails fast, and
// logs the same message so users know why SMART is disabled.
func TestNewSmartManagerLogsWithoutSmartctlOrSysfs(t *testing.T) {
	logs := captureSlog(t)
	stubSmartctlDetection(t)

	original := scanSysfsDevices
	scanSysfsDevices = func() []smartDevice { return nil }
	t.Cleanup(func() { scanSysfsDevices = original })

	sm, err := NewSmartManager()
	require.Error(t, err)
	assert.Nil(t, sm)
	assertSmartctlMissingLogged(t, logs.String(), "collecting=none")
}

// assertSmartctlMissingLogged checks the single info line logged when smartctl is missing.
func assertSmartctlMissingLogged(t *testing.T, logs, collectingAttr string) {
	t.Helper()
	assert.Equal(t, 1, strings.Count(logs, "smartctl not found"), "logged exactly once")
	assert.Contains(t, logs, "level=INFO")
	assert.Contains(t, logs, "beszel-agent:alpine")
	assert.Contains(t, logs, collectingAttr)
}
