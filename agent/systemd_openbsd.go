//go:build openbsd

package agent

// On OpenBSD, services are rc.d(8) scripts managed by rcctl(8). They are reported
// through the systemd service interface so the hub can list them like systemd units:
// enabled services (rcctl ls on) with their processes, CPU and memory, details from
// rcctl get and the rc.d script, and their syslog lines as logs.

import (
	"context"
	"errors"
	"fmt"
	"log/slog"
	"os"
	"os/exec"
	"path"
	"slices"
	"sort"
	"strings"
	"sync"
	"time"

	"github.com/henrygd/beszel/agent/utils"
	"github.com/henrygd/beszel/internal/entities/systemd"
	"github.com/shirou/gopsutil/v4/host"
)

const (
	rcRefreshInterval = 10 * time.Minute
	// rcBootGrace is the time after boot during which failed services are reported
	// as activating and refreshed every minute: /etc/rc starts package scripts and
	// cron (@reboot jobs) after the daemons, so services may still be starting.
	rcBootGrace      = 10 * time.Minute
	rcCommandTimeout = 30 * time.Second
	rcLogsTail       = 200
	rcLogReadLimit   = 4 * 1024 * 1024
)

// rcDefaultLogFiles are the files of the default syslog.conf, used when /etc/syslog.conf cannot be read.
var rcDefaultLogFiles = []string{"/var/log/daemon", "/var/log/messages", "/var/log/maillog", "/var/log/authlog", "/var/log/secure"}

// rcSyslogFiles returns the files written by syslogd(8), from /etc/syslog.conf.
func rcSyslogFiles() []rcSyslogFile {
	if data, err := os.ReadFile("/etc/syslog.conf"); err == nil {
		if files := parseSyslogConf(string(data)); len(files) > 0 {
			return files
		}
	}
	files := make([]rcSyslogFile, len(rcDefaultLogFiles))
	for i, name := range rcDefaultLogFiles {
		files[i] = rcSyslogFile{path: name}
	}
	return files
}

// rcServiceHistory is what the agent remembers about a service between refreshes.
type rcServiceHistory struct {
	mainPID        int
	activeSince    time.Time
	inactiveSince  time.Time
	activeExitTime time.Time
	restarts       uint32
}

// rcSnapshot is the current state of a service.
type rcSnapshot struct {
	script  rcScript
	state   string
	sub     string
	procs   []rcProcess
	mainPID int
	cpu     time.Duration
	rss     uint64
}

// systemdManager manages the collection of rc.d service statistics.
type systemdManager struct {
	sync.Mutex
	serviceStatsMap map[string]*systemd.Service
	history         map[string]*rcServiceHistory
	hasFreshStats   bool
	logsEnabled     bool
	patterns        []string
}

// newSystemdManager creates a manager for rc.d services, or nil if rcctl is not available.
func newSystemdManager() (*systemdManager, error) {
	if skip, _ := utils.GetEnv("SKIP_SYSTEMD"); skip == "true" {
		return nil, nil
	}
	if _, err := exec.LookPath("rcctl"); err != nil {
		slog.Debug("rcctl not available")
		return nil, nil
	}
	sm := &systemdManager{
		serviceStatsMap: make(map[string]*systemd.Service),
		history:         make(map[string]*rcServiceHistory),
		logsEnabled:     rcLogsEnabled(),
		patterns:        rcServicePatterns(),
	}
	_ = sm.getServiceStats(nil, true)
	go func() {
		for {
			interval := rcRefreshInterval
			if sinceBoot() < rcBootGrace {
				interval = time.Minute
			}
			time.Sleep(interval)
			_ = sm.getServiceStats(nil, true)
		}
	}()
	return sm, nil
}

// sinceBoot returns the time elapsed since the system booted (a large value if unknown).
func sinceBoot() time.Duration {
	boot, err := host.BootTime()
	if err != nil || boot == 0 {
		return 1 << 62
	}
	return time.Since(time.Unix(int64(boot), 0))
}

// rcLogsEnabled reports whether at least one syslog file can be read.
func rcLogsEnabled() bool {
	if skip, _ := utils.GetEnv("SKIP_SYSTEMD_LOGS"); skip == "true" {
		return false
	}
	for _, file := range rcSyslogFiles() {
		if f, err := os.Open(file.path); err == nil {
			f.Close()
			return true
		}
	}
	return false
}

// rcServicePatterns reads SERVICE_PATTERNS (glob patterns of rc.d service names).
func rcServicePatterns() []string {
	var patterns []string
	if env, _ := utils.GetEnv("SERVICE_PATTERNS"); env != "" {
		for pattern := range strings.SplitSeq(env, ",") {
			if pattern = strings.TrimSuffix(strings.TrimSpace(pattern), ".service"); pattern != "" {
				patterns = append(patterns, pattern)
			}
		}
	}
	return patterns
}

func (sm *systemdManager) wanted(name string) bool {
	if len(sm.patterns) == 0 {
		return true
	}
	for _, pattern := range sm.patterns {
		if ok, _ := path.Match(pattern, name); ok {
			return true
		}
	}
	return false
}

func rcCommand(ctx context.Context, name string, args ...string) (string, error) {
	cmd := exec.CommandContext(ctx, name, args...)
	cmd.Env = append(os.Environ(), "LC_ALL=C")
	out, err := cmd.Output()
	return string(out), err
}

func rcctlList(ctx context.Context, what string) ([]string, error) {
	out, err := rcCommand(ctx, "rcctl", "ls", what)
	if err != nil {
		exitErr, ok := errors.AsType[*exec.ExitError](err)
		// rcctl ls failed exits 1 when a service has failed; other errors
		// (such as "needs root privileges") are reported to the caller
		if !ok || exitErr.ExitCode() != 1 || len(strings.TrimSpace(string(exitErr.Stderr))) > 0 {
			return nil, err
		}
	}
	return strings.Fields(out), nil
}

func rcProcesses(ctx context.Context) ([]rcProcess, error) {
	out, err := rcCommand(ctx, "ps", rcPsArgs...)
	if err != nil {
		return nil, err
	}
	return parseRcProcesses(out, time.Local), nil
}

// rcCheckState is the result of rcctl check for a service.
type rcCheckState uint8

const (
	rcCheckUnknown rcCheckState = iota // rcctl could not tell (needs root for some checks)
	rcCheckOK
	rcCheckFailed
)

// rcCheck runs `rcctl check <service>`, which prints "service(ok)" or "service(failed)".
func rcCheck(ctx context.Context, name string) rcCheckState {
	cmd := exec.CommandContext(ctx, "rcctl", "check", name)
	cmd.Env = append(os.Environ(), "LC_ALL=C")
	out, _ := cmd.CombinedOutput()
	switch {
	case strings.Contains(string(out), "(ok)"):
		return rcCheckOK
	case strings.Contains(string(out), "(failed)"):
		return rcCheckFailed
	}
	return rcCheckUnknown
}

// rcFlags returns the effective daemon_flags of a service (rc.conf.local or script default).
func rcFlags(ctx context.Context, name string) string {
	out, _ := rcCommand(ctx, "rcctl", "get", name, "flags")
	return strings.TrimRight(out, "\n")
}

// rcInspect inspects one service. rcctl check decides whether it has failed; when
// rcctl cannot check it, a service with a process to look for is considered failed
// if that process is not running.
func rcInspect(name string, check rcCheckState, procs []rcProcess, flags string) (rcSnapshot, bool) {
	scriptPath := "/etc/rc.d/" + name
	content, err := os.ReadFile(scriptPath)
	if err != nil {
		// special services without a script (pf, ipsec, ...) or unreadable scripts
		return rcSnapshot{}, false
	}
	s := rcSnapshot{script: parseRcScript(scriptPath, string(content))}
	s.procs, s.mainPID = matchRcProcesses(procs, s.script, flags)
	for _, p := range s.procs {
		s.cpu += p.cpu
		s.rss += p.rssKB * 1024
	}
	switch {
	case check == rcCheckFailed:
		s.state, s.sub = "failed", "failed"
	case len(s.procs) > 0:
		s.state, s.sub = "active", "running"
	case check == rcCheckUnknown && (s.script.processPattern(flags) != nil || len(s.script.programs()) > 0):
		s.state, s.sub = "failed", "failed"
	default:
		// rcctl check succeeded without a matching process (custom rc_check)
		s.state, s.sub = "active", "exited"
	}
	return s, true
}

// refresh updates the stats of all enabled services. The caller must not hold the lock.
func (sm *systemdManager) refresh() {
	ctx, cancel := context.WithTimeout(context.Background(), rcCommandTimeout)
	defer cancel()
	enabled, err := rcctlList(ctx, "on")
	if err != nil {
		slog.Debug("rcctl ls on", "err", err)
		return
	}
	// rcctl ls failed needs root, rcctl check of a single service does not
	failedList, err := rcctlList(ctx, "failed")
	failedKnown := err == nil
	procs, err := rcProcesses(ctx)
	if err != nil {
		slog.Debug("ps", "err", err)
		return
	}
	now := time.Now()
	booting := sinceBoot() < rcBootGrace

	sm.Lock()
	defer sm.Unlock()
	current := make(map[string]struct{}, len(enabled))
	for _, name := range enabled {
		if !sm.wanted(name) {
			continue
		}
		check := rcCheckOK
		switch {
		case failedKnown && slices.Contains(failedList, name):
			check = rcCheckFailed
		case !failedKnown:
			check = rcCheck(ctx, name)
		}
		snap, ok := rcInspect(name, check, procs, rcFlags(ctx, name))
		if !ok {
			continue
		}
		if snap.state == "failed" && booting {
			snap.state, snap.sub = "activating", "dead"
		}
		current[name] = struct{}{}
		service, exists := sm.serviceStatsMap[name]
		if !exists {
			service = &systemd.Service{Name: name}
			sm.serviceStatsMap[name] = service
		}
		h := sm.history[name]
		if h == nil {
			h = &rcServiceHistory{}
			sm.history[name] = h
		}
		sm.updateHistory(h, snap, now)
		service.State = systemd.ParseServiceStatus(snap.state)
		service.Sub = systemd.ParseServiceSubState(snap.sub)
		service.Mem = snap.rss
		if snap.rss > service.MemPeak {
			service.MemPeak = snap.rss
		}
		service.UpdateCPUPercent(uint64(snap.cpu.Nanoseconds()))
	}
	for name := range sm.serviceStatsMap {
		if _, ok := current[name]; !ok {
			delete(sm.serviceStatsMap, name)
			delete(sm.history, name)
		}
	}
	sm.hasFreshStats = true
}

// updateHistory tracks restarts and state changes seen by the agent.
func (sm *systemdManager) updateHistory(h *rcServiceHistory, snap rcSnapshot, now time.Time) {
	if snap.mainPID != 0 {
		if h.mainPID != 0 && h.mainPID != snap.mainPID {
			h.restarts++
		}
		h.mainPID = snap.mainPID
		for _, p := range snap.procs {
			if p.pid == snap.mainPID {
				h.activeSince = p.start
			}
		}
		h.inactiveSince = time.Time{}
		return
	}
	if snap.state != "active" && h.inactiveSince.IsZero() {
		h.inactiveSince = now
		if !h.activeSince.IsZero() {
			h.activeExitTime = now
		}
	}
	h.mainPID = 0
}

// getServiceStats returns the rc.d services, refreshing them first if requested.
func (sm *systemdManager) getServiceStats(conn any, refresh bool) []*systemd.Service {
	if refresh {
		sm.refresh()
		return nil
	}
	sm.Lock()
	defer sm.Unlock()
	services := make([]*systemd.Service, 0, len(sm.serviceStatsMap))
	for _, service := range sm.serviceStatsMap {
		services = append(services, service)
	}
	sm.hasFreshStats = false
	return services
}

// getServiceStatsCount returns the number of rc.d services.
func (sm *systemdManager) getServiceStatsCount() int {
	sm.Lock()
	defer sm.Unlock()
	return len(sm.serviceStatsMap)
}

// getFailedServiceCount returns the number of rc.d services in a failed state.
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

func (sm *systemdManager) monitored(name string) bool {
	sm.Lock()
	defer sm.Unlock()
	_, ok := sm.serviceStatsMap[name]
	return ok
}

// getServiceDetails returns the details of a monitored rc.d service using the
// property names of systemd units, so the hub displays them the same way.
func (sm *systemdManager) getServiceDetails(name string) (systemd.ServiceDetails, error) {
	if !sm.monitored(name) {
		return nil, fmt.Errorf("service %q is not monitored", name)
	}
	ctx, cancel := context.WithTimeout(context.Background(), rcCommandTimeout)
	defer cancel()
	procs, err := rcProcesses(ctx)
	if err != nil {
		return nil, err
	}
	getOut, _ := rcCommand(ctx, "rcctl", "get", name)
	vars := parseRcctlGet(name, getOut)
	snap, ok := rcInspect(name, rcCheck(ctx, name), procs, vars["flags"])
	if !ok {
		return nil, fmt.Errorf("service %q has no rc.d script", name)
	}

	execStart := ""
	if !slices.Contains(rcNoProcessDaemons, snap.script.daemon) {
		execStart = strings.TrimSpace(snap.script.daemon + " " + vars["flags"])
	}
	description := snap.script.description
	if description == "" {
		description = "rc.d service " + name
		if execStart != "" {
			description = path.Base(snap.script.daemon) + " (rc.d)"
		}
	}
	preset := "base"
	if slices.Contains(rcPkgScripts(), name) || strings.HasPrefix(snap.script.daemon, "/usr/local/") {
		preset = "package"
	}
	result := "success"
	if snap.state == "failed" {
		result = "rcctl check failed"
	}

	details := systemd.ServiceDetails{
		"Id":             name,
		"Description":    description,
		"LoadState":      "loaded",
		"UnitFileState":  "enabled",
		"UnitFilePreset": preset,
		"FragmentPath":   snap.script.path,
		"ActiveState":    snap.state,
		"SubState":       snap.sub,
		"Result":         result,
		"TasksCurrent":   uint64(len(snap.procs)),
		"CPUUsageNSec":   uint64(snap.cpu.Nanoseconds()),
		"MemoryCurrent":  snap.rss,
		"ExecStart":      execStart,
		"User":           vars["user"],
		"LoginClass":     vars["class"],
		"Timeout":        vars["timeout"],
		"Rtable":         vars["rtable"],
		"Logger":         vars["logger"],
		"CanStart":       true,
		"CanStop":        !snap.script.noStop,
		"CanReload":      !snap.script.noReload,
	}
	if snap.mainPID != 0 {
		details["MainPID"] = uint32(snap.mainPID)
	}
	if len(snap.script.reqs) > 0 {
		details["Requires"] = snap.script.reqs
	}
	if docs := rcManPages(snap.script.programs()); len(docs) > 0 {
		details["Documentation"] = docs
	}

	sm.Lock()
	if service := sm.serviceStatsMap[name]; service != nil {
		details["MemoryPeak"] = max(service.MemPeak, snap.rss)
	}
	if h := sm.history[name]; h != nil {
		details["NRestarts"] = h.restarts
		if !h.activeExitTime.IsZero() {
			details["ActiveExitTimestamp"] = uint64(h.activeExitTime.UnixMicro())
		}
		if !h.inactiveSince.IsZero() && snap.mainPID == 0 {
			details["InactiveEnterTimestamp"] = uint64(h.inactiveSince.UnixMicro())
		}
	}
	sm.Unlock()
	for _, p := range snap.procs {
		if p.pid == snap.mainPID {
			details["ActiveEnterTimestamp"] = uint64(p.start.UnixMicro())
			details["ExecMainStartTimestampRealtime"] = uint64(p.start.UnixMicro())
		}
	}
	return details, nil
}

// rcPkgScripts returns the pkg_scripts list of rc.conf.local(8): services installed from packages.
func rcPkgScripts() []string {
	data, err := os.ReadFile("/etc/rc.conf.local")
	if err != nil {
		return nil
	}
	var scripts []string
	for line := range strings.SplitSeq(string(data), "\n") {
		if value, found := strings.CutPrefix(strings.TrimSpace(line), "pkg_scripts="); found {
			scripts = strings.Fields(strings.Trim(value, `"'`))
		}
	}
	return scripts
}

// rcManPages returns man page references for the service programs that have one.
func rcManPages(programs []string) []string {
	var docs []string
	for _, prog := range programs {
		name := path.Base(prog)
		for _, dir := range []string{"/usr/share/man", "/usr/local/man"} {
			found := false
			for _, section := range []string{"8", "1"} {
				if _, err := os.Stat(path.Join(dir, "man"+section, name+"."+section)); err == nil {
					docs = append(docs, "man:"+name+"("+section+")")
					found = true
					break
				}
			}
			if found {
				break
			}
		}
	}
	return docs
}

// getServiceLogs returns the newest log lines of a monitored service: the lines of
// the syslog files of syslog.conf whose tag is the service name or one of its
// programs (including the service output sent to syslog by daemon_logger), and the
// files the daemon writes itself (/var/log/<name>.log). Unreadable files are skipped.
func (sm *systemdManager) getServiceLogs(name string) (string, error) {
	if !sm.logsEnabled {
		return "", errors.New("service logs disabled")
	}
	if !sm.monitored(name) {
		return "", fmt.Errorf("service %q is not monitored", name)
	}
	content, err := os.ReadFile("/etc/rc.d/" + name)
	if err != nil {
		return "", err
	}
	names := []string{name}
	for _, prog := range parseRcScript("", string(content)).programs() {
		if base := path.Base(prog); !slices.Contains(names, base) {
			names = append(names, base)
		}
	}
	match := rcTagMatcher(names)
	now := time.Now()
	var lines []rcLogLine
	read := make(map[string]bool)
	for _, file := range rcSyslogFiles() {
		if read[file.path] || !file.accepts(match) {
			continue
		}
		read[file.path] = true
		if data, err := readTail(file.path, rcLogReadLimit); err == nil {
			lines = append(lines, parseRcSyslog(data, match, now)...)
		}
	}
	for _, file := range rcOwnLogFiles(names) {
		if read[file] {
			continue
		}
		read[file] = true
		info, err := os.Stat(file)
		if err != nil || !info.Mode().IsRegular() {
			continue
		}
		if data, err := readTail(file, rcLogReadLimit); err == nil {
			lines = append(lines, parsePlainLog(data, info.ModTime())...)
		}
	}
	sort.SliceStable(lines, func(i, j int) bool { return lines[i].time.Before(lines[j].time) })
	// the same message can be in several files (messages and a program file)
	seen := make(map[string]bool, len(lines))
	unique := lines[:0]
	for _, l := range lines {
		if !seen[l.text] {
			seen[l.text] = true
			unique = append(unique, l)
		}
	}
	lines = unique
	if len(lines) > rcLogsTail {
		lines = lines[len(lines)-rcLogsTail:]
	}
	// keep the newest lines within the size limit
	start, size := len(lines), 0
	for start > 0 && size+len(lines[start-1].text)+1 <= maxTotalLogSize {
		start--
		size += len(lines[start].text) + 1
	}
	var b strings.Builder
	b.Grow(size)
	for _, l := range lines[start:] {
		b.WriteString(l.text)
		b.WriteByte('\n')
	}
	return b.String(), nil
}

// readTail reads at most limit bytes from the end of a file, starting at a full line.
func readTail(name string, limit int64) (string, error) {
	f, err := os.Open(name)
	if err != nil {
		return "", err
	}
	defer f.Close()
	info, err := f.Stat()
	if err != nil {
		return "", err
	}
	offset := max(info.Size()-limit, 0)
	buf := make([]byte, info.Size()-offset)
	n, err := f.ReadAt(buf, offset)
	if err != nil && n == 0 {
		return "", err
	}
	data := string(buf[:n])
	if offset > 0 {
		if i := strings.IndexByte(data, '\n'); i >= 0 {
			data = data[i+1:]
		}
	}
	return data, nil
}
