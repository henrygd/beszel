//go:build linux

package agent

import (
	"bytes"
	"context"
	"errors"
	"fmt"
	"log/slog"
	"maps"
	"math"
	"os"
	"os/exec"
	"slices"
	"strconv"
	"strings"
	"sync"
	"time"

	"github.com/coreos/go-systemd/v22/dbus"
	"github.com/henrygd/beszel/agent/utils"
	"github.com/henrygd/beszel/internal/entities/systemd"
)

var errNoActiveTime = errors.New("no active time")
var errSystemdLogLimitReached = errors.New("systemd log size limit reached")

const systemdLogsTail = 200

// canReadSystemJournal probes whether the agent's current credentials can read
// the system journal. A successful empty result is still readable: entries may
// be written after the agent starts.
func canReadSystemJournal() bool {
	ctx, cancel := context.WithTimeout(context.Background(), 2100*time.Millisecond)
	defer cancel()

	_, err := exec.CommandContext(ctx, "journalctl", "--system", "--quiet", "--no-pager", "--lines", "1").Output()
	return err == nil
}

// systemdLogsEnabled reports whether service logs can be served to the hub.
func systemdLogsEnabled() bool {
	if skip, _ := utils.GetEnv("SKIP_SYSTEMD_LOGS"); skip == "true" {
		return false
	}
	return canReadSystemJournal()
}

// limitedBuffer bounds command output before it is sent over the agent connection.
type limitedBuffer struct {
	buffer bytes.Buffer
	limit  int
}

func (b *limitedBuffer) Write(p []byte) (int, error) {
	remaining := b.limit - b.buffer.Len()
	if remaining <= 0 {
		return 0, errSystemdLogLimitReached
	}
	if len(p) > remaining {
		_, _ = b.buffer.Write(p[:remaining])
		return remaining, errSystemdLogLimitReached
	}
	return b.buffer.Write(p)
}

func (b *limitedBuffer) String() string {
	return b.buffer.String()
}

// systemdManager manages the collection of systemd service statistics.
type systemdManager struct {
	sync.Mutex
	serviceStatsMap map[string]*systemd.Service
	isRunning       bool
	hasFreshStats   bool
	logsEnabled     bool     // journal logs can be read and are not disabled via SKIP_SYSTEMD_LOGS
	patterns        []string // guarded by the embedded mutex; replaced, never mutated
	patternsFromEnv bool     // SERVICE_PATTERNS is set, so hub patterns are ignored
}

// isSystemdAvailable checks if systemd is used on the system to avoid unnecessary connection attempts (#1548)
func isSystemdAvailable() bool {
	paths := []string{
		"/run/systemd/system",
		"/run/dbus/system_bus_socket",
		"/var/run/dbus/system_bus_socket",
	}
	for _, path := range paths {
		if _, err := os.Stat(path); err == nil {
			return true
		}
	}
	if data, err := os.ReadFile("/proc/1/comm"); err == nil {
		return strings.TrimSpace(string(data)) == "systemd"
	}
	return false
}

// newSystemdManager creates a new systemdManager.
func newSystemdManager() (*systemdManager, error) {
	if skipSystemd, _ := utils.GetEnv("SKIP_SYSTEMD"); skipSystemd == "true" {
		return nil, nil
	}

	// Check if systemd is available on the system before attempting connection
	if !isSystemdAvailable() {
		slog.Debug("Systemd not available")
		return nil, nil
	}

	conn, err := dbus.NewSystemConnectionContext(context.Background())
	if err != nil {
		slog.Debug("Error connecting to systemd", "err", err, "ref", "https://beszel.dev/guide/systemd")
		return nil, err
	}

	// dbus may be present without systemd (e.g. runit, OpenRC), so verify systemd is on the bus (#2555)
	if _, err := conn.GetManagerProperty("Version"); err != nil {
		conn.Close()
		slog.Debug("Systemd not available on dbus", "err", err)
		return nil, nil
	}

	manager := &systemdManager{
		serviceStatsMap: make(map[string]*systemd.Service),
		logsEnabled:     systemdLogsEnabled(),
		patterns:        getServicePatterns(),
	}
	if envPatterns, _ := utils.GetEnv("SERVICE_PATTERNS"); envPatterns != "" {
		manager.patternsFromEnv = true
	}

	manager.startWorker(conn)

	return manager, nil
}

func (sm *systemdManager) startWorker(conn *dbus.Conn) {
	if sm.isRunning {
		return
	}
	sm.isRunning = true
	// prime the service stats map with the current services
	_ = sm.getServiceStats(conn, true)
	// update the services every 10 minutes
	go func() {
		for {
			time.Sleep(time.Minute * 10)
			_ = sm.getServiceStats(nil, true)
		}
	}()
}

// getServiceStatsCount returns the number of systemd services.
func (sm *systemdManager) getServiceStatsCount() int {
	return len(sm.serviceStatsMap)
}

// getFailedServiceCount returns the number of systemd services in a failed state.
func (sm *systemdManager) getFailedServiceCount() uint16 {
	sm.Lock()
	defer sm.Unlock()
	count := uint16(0)
	for _, service := range sm.serviceStatsMap {
		if service.State == systemd.StatusFailed {
			count++
		}
	}
	return count
}

// getServiceStats collects statistics for all running systemd services.
func (sm *systemdManager) getServiceStats(conn *dbus.Conn, refresh bool) []*systemd.Service {
	// start := time.Now()
	// defer func() {
	// 	slog.Info("systemdManager.getServiceStats", "duration", time.Since(start))
	// }()

	var services []*systemd.Service
	var err error

	if !refresh {
		// return nil
		sm.Lock()
		defer sm.Unlock()
		for _, service := range sm.serviceStatsMap {
			services = append(services, service)
		}
		sm.hasFreshStats = false
		return services
	}

	if conn == nil || !conn.Connected() {
		conn, err = dbus.NewSystemConnectionContext(context.Background())
		if err != nil {
			return nil
		}
		defer conn.Close()
	}

	sm.Lock()
	patterns := sm.patterns
	sm.Unlock()
	units, err := conn.ListUnitsByPatternsContext(context.Background(), []string{"loaded"}, patterns)
	if err != nil {
		slog.Error("Error listing systemd service units", "err", err)
		return nil
	}

	// Track which units are currently present to remove stale entries
	currentUnits := make(map[string]struct{}, len(units))

	for _, unit := range units {
		currentUnits[unit.Name] = struct{}{}
		service, err := sm.updateServiceStats(conn, unit)
		if err != nil {
			continue
		}
		services = append(services, service)
	}

	// Remove services that no longer exist in systemd
	sm.Lock()
	for unitName := range sm.serviceStatsMap {
		if _, exists := currentUnits[unitName]; !exists {
			delete(sm.serviceStatsMap, unitName)
		}
	}
	sm.Unlock()

	sm.hasFreshStats = true
	return services
}

// keepUnit reports whether a unit should be listed. Units that are loaded but
// have never been active are skipped. Failed units are kept without calling
// activeEnterTimestamp: a service that fails while starting, such as a
// Type=oneshot service without RemainAfterExit, never becomes active, so its
// ActiveEnterTimestamp is never set (#2776).
//
// When a skipped unit is inactive again, its entry from an earlier update is
// removed so that a failed oneshot which has since succeeded is not kept as
// failed. While it is running again, its last state is kept so that the failed
// count doesn't drop mid-run. The caller must hold the lock.
func (sm *systemdManager) keepUnit(unit dbus.UnitStatus, activeEnterTimestamp func() (any, error)) (bool, error) {
	if unit.ActiveState == "failed" {
		return true, nil
	}
	value, err := activeEnterTimestamp()
	if err != nil {
		return false, err
	}
	if ts, ok := value.(uint64); ok && ts != 0 && ts != math.MaxUint64 {
		return true, nil
	}
	if unit.ActiveState == "inactive" {
		delete(sm.serviceStatsMap, unit.Name)
	}
	return false, nil
}

// updateServiceStats updates the statistics for a single systemd service.
func (sm *systemdManager) updateServiceStats(conn *dbus.Conn, unit dbus.UnitStatus) (*systemd.Service, error) {
	sm.Lock()
	defer sm.Unlock()

	ctx := context.Background()

	// skip services that have never been active (no active since time), see keepUnit
	keep, err := sm.keepUnit(unit, func() (any, error) {
		prop, err := conn.GetUnitTypePropertyContext(ctx, unit.Name, "Unit", "ActiveEnterTimestamp")
		if err != nil {
			return nil, err
		}
		return prop.Value.Value(), nil
	})
	if err != nil {
		return nil, err
	}
	if !keep {
		return nil, errNoActiveTime
	}

	service, serviceExists := sm.serviceStatsMap[unit.Name]
	if !serviceExists {
		service = &systemd.Service{Name: unescapeServiceName(strings.TrimSuffix(unit.Name, ".service"))}
		sm.serviceStatsMap[unit.Name] = service
	}

	memPeak := service.MemPeak
	if memPeakProp, err := conn.GetUnitTypePropertyContext(ctx, unit.Name, "Service", "MemoryPeak"); err == nil {
		// If memPeak is MaxUint64 the api is saying it's not available
		if v, ok := memPeakProp.Value.Value().(uint64); ok && v != math.MaxUint64 {
			memPeak = v
		}
	}

	var memUsage uint64
	if memProp, err := conn.GetUnitTypePropertyContext(ctx, unit.Name, "Service", "MemoryCurrent"); err == nil {
		// If memUsage is MaxUint64 the api is saying it's not available
		if v, ok := memProp.Value.Value().(uint64); ok && v != math.MaxUint64 {
			memUsage = v
		}
	}

	service.State = systemd.ParseServiceStatus(unit.ActiveState)
	service.Sub = systemd.ParseServiceSubState(unit.SubState)

	// some systems always return 0 for mem peak, so we should update the peak if the current usage is greater
	if memUsage > memPeak {
		memPeak = memUsage
	}

	var cpuUsage uint64
	if cpuProp, err := conn.GetUnitTypePropertyContext(ctx, unit.Name, "Service", "CPUUsageNSec"); err == nil {
		if v, ok := cpuProp.Value.Value().(uint64); ok {
			cpuUsage = v
		}
	}

	service.Mem = memUsage
	if memPeak > service.MemPeak {
		service.MemPeak = memPeak
	}
	service.UpdateCPUPercent(cpuUsage)

	return service, nil
}

// serviceUnitName preserves monitored timer units and defaults bare names to services.
func serviceUnitName(name string) string {
	if strings.HasSuffix(name, ".service") || strings.HasSuffix(name, ".timer") {
		return name
	}
	return name + ".service"
}

// getServiceDetails collects extended information for a specific systemd service.
func (sm *systemdManager) getServiceDetails(serviceName string) (systemd.ServiceDetails, error) {
	conn, err := dbus.NewSystemConnectionContext(context.Background())
	if err != nil {
		return nil, err
	}
	defer conn.Close()

	unitName := serviceUnitName(serviceName)

	ctx := context.Background()
	props, err := conn.GetUnitPropertiesContext(ctx, unitName)
	if err != nil {
		return nil, err
	}

	// Start with all unit properties
	details := make(systemd.ServiceDetails)
	maps.Copy(details, props)

	// // Add service-specific properties
	servicePropNames := []string{
		"MainPID", "ExecMainPID", "TasksCurrent", "TasksMax",
		"MemoryCurrent", "MemoryPeak", "MemoryLimit", "CPUUsageNSec",
		"NRestarts", "ExecMainStartTimestampRealtime", "Result",
	}

	for _, propName := range servicePropNames {
		if variant, err := conn.GetUnitTypePropertyContext(ctx, unitName, "Service", propName); err == nil {
			value := variant.Value.Value()
			// Check if the value is MaxUint64, which indicates unlimited/infinite
			if uint64Value, ok := value.(uint64); ok && uint64Value == math.MaxUint64 {
				// Set to nil to indicate unlimited - frontend will handle this appropriately
				details[propName] = nil
			} else {
				details[propName] = value
			}
		}
	}

	return details, nil
}

// monitoredUnitName resolves a service name to the unit name of a monitored
// service. Only monitored units are accepted so a request can't read other
// journal entries (journalctl --unit also accepts glob patterns).
func (sm *systemdManager) monitoredUnitName(serviceName string) (string, bool) {
	sm.Lock()
	defer sm.Unlock()

	unitName := serviceUnitName(serviceName)
	if _, ok := sm.serviceStatsMap[unitName]; ok {
		return unitName, true
	}
	// Service names are unescaped, so match against the stored name as well.
	for unitName, service := range sm.serviceStatsMap {
		if service.Name == serviceName {
			return unitName, true
		}
	}
	return "", false
}

// getServiceLogs returns the newest journal entries for a monitored service.
// journalctl receives the unit name as an argument (rather than through a
// shell), so a service name can never alter the command being run.
func (sm *systemdManager) getServiceLogs(serviceName string) (string, error) {
	if !sm.logsEnabled {
		return "", errors.New("systemd logs disabled")
	}
	unitName, ok := sm.monitoredUnitName(serviceName)
	if !ok {
		return "", fmt.Errorf("service %q is not monitored", serviceName)
	}

	ctx, cancel := context.WithTimeout(context.Background(), 2100*time.Millisecond)
	defer cancel()

	// No --system: journald (SplitMode=uid) stores output from services running
	// as a non-system User= in user-UID.journal, which --system excludes.
	// --unit still restricts results to the system unit.
	cmd := exec.CommandContext(ctx, "journalctl", "--quiet", "--no-pager", "--output=short-iso", "--unit", unitName, "--lines", strconv.Itoa(systemdLogsTail))
	output := limitedBuffer{limit: maxTotalLogSize}
	cmd.Stdout = &output
	stderr := limitedBuffer{limit: 1024}
	cmd.Stderr = &stderr
	if err := cmd.Run(); err != nil {
		if errors.Is(err, errSystemdLogLimitReached) {
			return output.String(), nil
		}
		if ctx.Err() != nil {
			return "", ctx.Err()
		}
		message := strings.TrimSpace(stderr.String())
		if message != "" {
			return "", fmt.Errorf("journalctl failed: %s", message)
		}
		return "", fmt.Errorf("journalctl failed: %w", err)
	}

	return output.String(), nil
}

// unescapeServiceName unescapes systemd service names that contain C-style escape sequences like \x2d
func unescapeServiceName(name string) string {
	if !strings.Contains(name, "\\x") {
		return name
	}
	unescaped, err := strconv.Unquote("\"" + name + "\"")
	if err != nil {
		return name
	}
	return unescaped
}

// setHubServicePatterns replaces the service patterns with those configured in
// the hub. It does nothing if SERVICE_PATTERNS is set, which takes precedence.
// Empty patterns restore the default.
func (sm *systemdManager) setHubServicePatterns(raw []string) {
	if sm.patternsFromEnv {
		slog.Debug("Ignoring hub service patterns; SERVICE_PATTERNS is set")
		return
	}
	patterns := normalizeServicePatterns(raw)
	sm.Lock()
	changed := !slices.Equal(sm.patterns, patterns)
	sm.patterns = patterns
	sm.Unlock()
	if !changed {
		return
	}
	slog.Info("Hub service patterns", "patterns", patterns)
	// Refresh now instead of waiting for the next 10 minute update.
	if sm.isRunning {
		go sm.getServiceStats(nil, true)
	}
}

// getServicePatterns returns the list of service patterns to match.
// It reads from the SERVICE_PATTERNS environment variable if set,
// otherwise defaults to "*.service".
func getServicePatterns() []string {
	envPatterns, _ := utils.GetEnv("SERVICE_PATTERNS")
	return normalizeServicePatterns(strings.Split(envPatterns, ","))
}

// normalizeServicePatterns trims patterns, drops blanks and adds the ".service"
// suffix to those without an explicit unit type. Defaults to "*.service" if empty.
func normalizeServicePatterns(raw []string) []string {
	patterns := []string{}
	for _, pattern := range raw {
		pattern = strings.TrimSpace(pattern)
		if pattern == "" {
			continue
		}
		if !strings.HasSuffix(pattern, "timer") && !strings.HasSuffix(pattern, ".service") {
			pattern += ".service"
		}
		patterns = append(patterns, pattern)
	}
	if len(patterns) == 0 {
		patterns = []string{"*.service"}
	}
	return patterns
}
