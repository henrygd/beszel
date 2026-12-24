//go:build linux && testing

package agent

import (
	"errors"
	"math"
	"os"
	"os/exec"
	"path/filepath"
	"strings"
	"testing"
	"time"

	"github.com/coreos/go-systemd/v22/dbus"
	"github.com/henrygd/beszel/internal/entities/systemd"
	"github.com/stretchr/testify/assert"
)

func TestUnescapeServiceName(t *testing.T) {
	tests := []struct {
		input    string
		expected string
	}{
		{"nginx.service", "nginx.service"},                                     // No escaping needed
		{"test\\x2dwith\\x2ddashes.service", "test-with-dashes.service"},       // \x2d is dash
		{"service\\x20with\\x20spaces.service", "service with spaces.service"}, // \x20 is space
		{"mixed\\x2dand\\x2dnormal", "mixed-and-normal"},                       // Mixed escaped and normal
		{"no-escape-here", "no-escape-here"},                                   // No escape sequences
		{"", ""},                                                               // Empty string
		{"\\x2d\\x2d", "--"},                                                   // Multiple escapes
	}

	for _, test := range tests {
		t.Run(test.input, func(t *testing.T) {
			result := unescapeServiceName(test.input)
			assert.Equal(t, test.expected, result)
		})
	}
}

func TestLimitedBuffer(t *testing.T) {
	buffer := limitedBuffer{limit: 5}

	n, err := buffer.Write([]byte("abcdef"))
	assert.Equal(t, 5, n)
	assert.ErrorIs(t, err, errSystemdLogLimitReached)
	assert.Equal(t, "abcde", buffer.String())

	n, err = buffer.Write([]byte("g"))
	assert.Zero(t, n)
	assert.True(t, errors.Is(err, errSystemdLogLimitReached))
}

func TestLimitedBufferCapsExecOutput(t *testing.T) {
	buffer := limitedBuffer{limit: 5}
	cmd := exec.Command("sh", "-c", "printf 'abcdef'")
	cmd.Stdout = &buffer

	err := cmd.Run()
	assert.ErrorIs(t, err, errSystemdLogLimitReached)
	assert.Equal(t, "abcde", buffer.String())
}

func TestServiceUnitName(t *testing.T) {
	tests := map[string]string{
		"nginx":         "nginx.service",
		"nginx.service": "nginx.service",
		"backup.timer":  "backup.timer",
	}
	for input, want := range tests {
		t.Run(input, func(t *testing.T) {
			assert.Equal(t, want, serviceUnitName(input))
		})
	}
}

func TestKeepUnit(t *testing.T) {
	tests := []struct {
		name        string
		activeState string
		timestamp   any  // ActiveEnterTimestamp value
		hadEntry    bool // unit has a failed entry from an earlier update
		wantKeep    bool
		wantLookup  bool // ActiveEnterTimestamp is read
		wantEntry   bool // failed entry is still there afterwards
	}{
		{name: "active unit with timestamp", activeState: "active", timestamp: uint64(1762500000000000), wantKeep: true, wantLookup: true},
		{name: "never-run inactive unit", activeState: "inactive", timestamp: uint64(0), wantLookup: true},
		{name: "failed oneshot with timestamp 0", activeState: "failed", timestamp: uint64(0), wantKeep: true},
		{name: "timestamp MaxUint64", activeState: "inactive", timestamp: uint64(math.MaxUint64), wantLookup: true},
		{name: "timestamp not a uint64", activeState: "inactive", timestamp: "unexpected", wantLookup: true},
		{name: "recovered oneshot removes stale entry", activeState: "inactive", timestamp: uint64(0), hadEntry: true, wantLookup: true},
		{name: "failed oneshot running again keeps entry", activeState: "activating", timestamp: uint64(0), hadEntry: true, wantLookup: true, wantEntry: true},
	}

	for _, tt := range tests {
		t.Run(tt.name, func(t *testing.T) {
			sm := &systemdManager{serviceStatsMap: map[string]*systemd.Service{}}
			if tt.hadEntry {
				sm.serviceStatsMap["backup.service"] = &systemd.Service{Name: "backup", State: systemd.StatusFailed}
			}
			lookedUp := false

			keep, err := sm.keepUnit(dbus.UnitStatus{Name: "backup.service", ActiveState: tt.activeState}, func() (any, error) {
				lookedUp = true
				return tt.timestamp, nil
			})

			assert.NoError(t, err)
			assert.Equal(t, tt.wantKeep, keep)
			assert.Equal(t, tt.wantLookup, lookedUp)
			assert.Equal(t, tt.wantEntry, sm.serviceStatsMap["backup.service"] != nil)
			wantCount := 0
			if tt.wantEntry {
				wantCount = 1
			}
			assert.Equal(t, wantCount, sm.getServiceStatsCount())
			assert.EqualValues(t, wantCount, sm.getFailedServiceCount())
		})
	}

	t.Run("lookup error keeps existing entry", func(t *testing.T) {
		sm := &systemdManager{serviceStatsMap: map[string]*systemd.Service{
			"backup.service": {Name: "backup", State: systemd.StatusFailed},
		}}
		lookupErr := errors.New("dbus error")

		keep, err := sm.keepUnit(dbus.UnitStatus{Name: "backup.service", ActiveState: "inactive"}, func() (any, error) {
			return nil, lookupErr
		})

		assert.ErrorIs(t, err, lookupErr)
		assert.False(t, keep)
		assert.Contains(t, sm.serviceStatsMap, "backup.service")
	})
}

func TestCanReadSystemJournal(t *testing.T) {
	tests := []struct {
		name   string
		script string
		want   bool
	}{
		{"readable", "#!/bin/sh\nprintf 'system log\\n'\n", true},
		{"empty", "#!/bin/sh\nexit 0\n", true},
		{"denied", "#!/bin/sh\nexit 1\n", false},
	}
	for _, test := range tests {
		t.Run(test.name, func(t *testing.T) {
			dir := t.TempDir()
			if err := os.WriteFile(filepath.Join(dir, "journalctl"), []byte(test.script), 0755); err != nil {
				t.Fatal(err)
			}
			t.Setenv("PATH", dir+":"+os.Getenv("PATH"))
			assert.Equal(t, test.want, canReadSystemJournal())
		})
	}
}

func TestGetServiceLogsOnlyMonitoredUnits(t *testing.T) {
	// Fake journalctl prints the unit it was asked for
	dir := t.TempDir()
	script := "#!/bin/sh\nwhile [ $# -gt 0 ]; do [ \"$1\" = --unit ] && printf '%s' \"$2\"; shift; done\n"
	if err := os.WriteFile(filepath.Join(dir, "journalctl"), []byte(script), 0755); err != nil {
		t.Fatal(err)
	}
	t.Setenv("PATH", dir+":"+os.Getenv("PATH"))

	sm := &systemdManager{logsEnabled: true, serviceStatsMap: map[string]*systemd.Service{
		"nginx.service":       {Name: "nginx"},
		"backup.timer":        {Name: "backup.timer"},
		"foo\\x2dbar.service": {Name: "foo-bar"},
		"getty@tty1.service":  {Name: "getty@tty1"},
	}}

	tests := []struct {
		name string
		want string
	}{
		{"nginx", "nginx.service"},
		{"nginx.service", "nginx.service"},
		{"backup.timer", "backup.timer"},
		{"foo-bar", "foo\\x2dbar.service"},
		{"getty@tty1", "getty@tty1.service"},
	}
	for _, test := range tests {
		t.Run(test.name, func(t *testing.T) {
			logs, err := sm.getServiceLogs(test.name)
			assert.NoError(t, err)
			assert.Equal(t, test.want, logs)
		})
	}

	for _, name := range []string{"sshd", "*", "*.service", "nginx*"} {
		t.Run("rejects "+name, func(t *testing.T) {
			logs, err := sm.getServiceLogs(name)
			assert.Error(t, err)
			assert.Empty(t, logs)
		})
	}

	t.Run("disabled", func(t *testing.T) {
		sm.logsEnabled = false
		logs, err := sm.getServiceLogs("nginx")
		assert.Error(t, err)
		assert.Empty(t, logs)
	})
}

func TestSystemdLogsEnabled(t *testing.T) {
	dir := t.TempDir()
	if err := os.WriteFile(filepath.Join(dir, "journalctl"), []byte("#!/bin/sh\nexit 0\n"), 0755); err != nil {
		t.Fatal(err)
	}
	t.Setenv("PATH", dir+":"+os.Getenv("PATH"))

	assert.True(t, systemdLogsEnabled())

	t.Setenv("SKIP_SYSTEMD_LOGS", "true")
	assert.False(t, systemdLogsEnabled())
}

func TestUnescapeServiceNameInvalid(t *testing.T) {
	// Test invalid escape sequences - should return original string
	invalidInputs := []string{
		"invalid\\x",   // Incomplete escape
		"invalid\\xZZ", // Invalid hex
		"invalid\\x2",  // Incomplete hex
		"invalid\\xyz", // Not a valid escape
	}

	for _, input := range invalidInputs {
		t.Run(input, func(t *testing.T) {
			result := unescapeServiceName(input)
			assert.Equal(t, input, result, "Invalid escape sequences should return original string")
		})
	}
}

func TestIsSystemdAvailable(t *testing.T) {
	// Note: This test's result will vary based on the actual system running the tests
	// On systems with systemd, it should return true
	// On systems without systemd, it should return false
	result := isSystemdAvailable()

	// Check if the systemd directory or a dbus socket exists, or PID 1 is systemd
	pathExists := false
	for _, path := range []string{"/run/systemd/system", "/run/dbus/system_bus_socket", "/var/run/dbus/system_bus_socket"} {
		if _, err := os.Stat(path); err == nil {
			pathExists = true
			break
		}
	}

	pid1IsSystemd := false
	if data, err := os.ReadFile("/proc/1/comm"); err == nil {
		pid1IsSystemd = strings.TrimSpace(string(data)) == "systemd"
	}

	expected := pathExists || pid1IsSystemd

	assert.Equal(t, expected, result, "isSystemdAvailable should correctly detect systemd presence")

	// Log the result for informational purposes
	if result {
		t.Log("Systemd is available on this system")
	} else {
		t.Log("Systemd is not available on this system")
	}
}

func TestGetServicePatterns(t *testing.T) {
	tests := []struct {
		name           string
		prefixedEnv    string
		unprefixedEnv  string
		expected       []string
		cleanupEnvVars bool
	}{
		{
			name:           "default when no env var set",
			prefixedEnv:    "",
			unprefixedEnv:  "",
			expected:       []string{"*.service"},
			cleanupEnvVars: true,
		},
		{
			name:           "single pattern with prefixed env",
			prefixedEnv:    "nginx",
			unprefixedEnv:  "",
			expected:       []string{"nginx.service"},
			cleanupEnvVars: true,
		},
		{
			name:           "single pattern with unprefixed env",
			prefixedEnv:    "",
			unprefixedEnv:  "nginx",
			expected:       []string{"nginx.service"},
			cleanupEnvVars: true,
		},
		{
			name:           "prefixed env takes precedence",
			prefixedEnv:    "nginx",
			unprefixedEnv:  "apache",
			expected:       []string{"nginx.service"},
			cleanupEnvVars: true,
		},
		{
			name:           "multiple patterns",
			prefixedEnv:    "nginx,apache,postgresql",
			unprefixedEnv:  "",
			expected:       []string{"nginx.service", "apache.service", "postgresql.service"},
			cleanupEnvVars: true,
		},
		{
			name:           "patterns with .service suffix",
			prefixedEnv:    "nginx.service,apache.service",
			unprefixedEnv:  "",
			expected:       []string{"nginx.service", "apache.service"},
			cleanupEnvVars: true,
		},
		{
			name:           "mixed patterns with and without suffix",
			prefixedEnv:    "nginx.service,apache,postgresql.service",
			unprefixedEnv:  "",
			expected:       []string{"nginx.service", "apache.service", "postgresql.service"},
			cleanupEnvVars: true,
		},
		{
			name:           "patterns with whitespace",
			prefixedEnv:    " nginx , apache , postgresql ",
			unprefixedEnv:  "",
			expected:       []string{"nginx.service", "apache.service", "postgresql.service"},
			cleanupEnvVars: true,
		},
		{
			name:           "empty patterns are skipped",
			prefixedEnv:    "nginx,,apache,  ,postgresql",
			unprefixedEnv:  "",
			expected:       []string{"nginx.service", "apache.service", "postgresql.service"},
			cleanupEnvVars: true,
		},
		{
			name:           "wildcard pattern",
			prefixedEnv:    "*nginx*,*apache*",
			unprefixedEnv:  "",
			expected:       []string{"*nginx*.service", "*apache*.service"},
			cleanupEnvVars: true,
		},
		{
			name:           "opt into timer monitoring",
			prefixedEnv:    "nginx.service,docker,apache.timer",
			unprefixedEnv:  "",
			expected:       []string{"nginx.service", "docker.service", "apache.timer"},
			cleanupEnvVars: true,
		},
	}

	for _, tt := range tests {
		t.Run(tt.name, func(t *testing.T) {
			// Set up environment variables
			if tt.prefixedEnv != "" {
				t.Setenv("BESZEL_AGENT_SERVICE_PATTERNS", tt.prefixedEnv)
			}
			if tt.unprefixedEnv != "" {
				t.Setenv("SERVICE_PATTERNS", tt.unprefixedEnv)
			}

			// Run the function
			result := getServicePatterns()

			// Verify results
			assert.Equal(t, tt.expected, result, "Patterns should match expected values")
		})
	}
}

func TestAddTimerDetails(t *testing.T) {
	now := time.UnixMicro(1_800_000_000_000_000)
	monotonicNow := time.Hour
	hour := uint64(time.Hour / time.Microsecond)
	calendarNext := uint64(now.UnixMicro()) + 2*hour

	tests := []struct {
		name     string
		props    map[string]any
		last     any
		next     any
		schedule []string
	}{
		{
			name: "calendar",
			props: map[string]any{
				"LastTriggerUSec":         uint64(1_799_999_000_000_000),
				"NextElapseUSecRealtime":  calendarNext,
				"NextElapseUSecMonotonic": uint64(0),
				"TimersCalendar":          [][]any{{"OnCalendar", "*-*-* 06:00:00", calendarNext}},
				"TimersMonotonic":         [][]any{},
			},
			last:     int64(1_799_999_000_000_000),
			next:     int64(calendarNext),
			schedule: []string{"OnCalendar=*-*-* 06:00:00"},
		},
		{
			// the next run is relative to boot and must be converted to a date
			name: "monotonic",
			props: map[string]any{
				"LastTriggerUSec":         uint64(0),
				"NextElapseUSecRealtime":  uint64(0),
				"NextElapseUSecMonotonic": 2 * hour,
				"TimersMonotonic":         [][]any{{"OnUnitActiveUSec", 24 * hour, 2 * hour}, {"OnBootUSec", hour / 4, hour / 4}},
			},
			next:     now.Add(time.Hour).UnixMicro(),
			schedule: []string{"OnUnitActiveSec=24h", "OnBootSec=15m"},
		},
		{
			name: "earliest of both",
			props: map[string]any{
				"NextElapseUSecRealtime":  calendarNext,
				"NextElapseUSecMonotonic": 2 * hour,
			},
			next:     now.Add(time.Hour).UnixMicro(),
			schedule: []string{},
		},
		{
			name: "not scheduled",
			props: map[string]any{
				"LastTriggerUSec":         uint64(0),
				"NextElapseUSecRealtime":  uint64(math.MaxUint64),
				"NextElapseUSecMonotonic": uint64(math.MaxUint64),
			},
			schedule: []string{},
		},
	}
	for _, tt := range tests {
		t.Run(tt.name, func(t *testing.T) {
			details := systemd.ServiceDetails{}
			addTimerDetails(details, tt.props, now, monotonicNow)
			assert.Equal(t, tt.last, details["LastTriggerUSec"])
			assert.Equal(t, tt.next, details["NextElapseUSec"])
			assert.Equal(t, tt.schedule, details["TimerSchedule"])
		})
	}
}

func TestFormatTimerSpan(t *testing.T) {
	assert.Equal(t, "24h", formatTimerSpan(24*time.Hour))
	assert.Equal(t, "1h30m", formatTimerSpan(90*time.Minute))
	assert.Equal(t, "10m", formatTimerSpan(10*time.Minute))
	assert.Equal(t, "30s", formatTimerSpan(30*time.Second))
	assert.Equal(t, "0s", formatTimerSpan(0))
}

func TestAddTimerJobDetails(t *testing.T) {
	second := uint64(time.Second / time.Microsecond)
	tests := []struct {
		name     string
		props    map[string]any
		expected systemd.ServiceDetails
	}{
		{
			name:     "never ran",
			props:    map[string]any{"Result": "success", "InactiveExitTimestampMonotonic": uint64(0)},
			expected: systemd.ServiceDetails{},
		},
		{
			name: "succeeded",
			props: map[string]any{
				"Result": "success", "ExecMainStatus": int32(0), "SubState": "dead",
				"InactiveExitTimestampMonotonic": 10 * second, "InactiveEnterTimestampMonotonic": 13 * second,
			},
			expected: systemd.ServiceDetails{"JobResult": "success", "JobDurationUSec": int64(3 * second), "JobExitStatus": int32(0)},
		},
		{
			name: "failed",
			props: map[string]any{
				"Result": "exit-code", "ExecMainStatus": int32(1), "SubState": "failed",
				"InactiveExitTimestampMonotonic": 10 * second, "InactiveEnterTimestampMonotonic": 11 * second,
			},
			expected: systemd.ServiceDetails{"JobResult": "exit-code", "JobDurationUSec": int64(second), "JobExitStatus": int32(1)},
		},
		{
			// the end time is still the one of the previous run
			name: "running again",
			props: map[string]any{
				"Result": "success", "SubState": "start",
				"InactiveExitTimestampMonotonic": 20 * second, "InactiveEnterTimestampMonotonic": 13 * second,
			},
			expected: systemd.ServiceDetails{"JobResult": "running"},
		},
		{
			name: "finished with RemainAfterExit",
			props: map[string]any{
				"Result": "success", "ExecMainStatus": int32(0), "SubState": "exited",
				"InactiveExitTimestampMonotonic": 10 * second, "ActiveEnterTimestampMonotonic": 12 * second,
			},
			expected: systemd.ServiceDetails{"JobResult": "success", "JobDurationUSec": int64(2 * second), "JobExitStatus": int32(0)},
		},
	}
	for _, tt := range tests {
		t.Run(tt.name, func(t *testing.T) {
			details := systemd.ServiceDetails{}
			addTimerJobDetails(details, tt.props)
			assert.Equal(t, tt.expected, details)
		})
	}
}
