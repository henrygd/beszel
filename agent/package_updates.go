package agent

import (
	"bufio"
	"context"
	"encoding/json"
	"errors"
	"fmt"
	"log/slog"
	"os"
	"os/exec"
	"path/filepath"
	"runtime"
	"slices"
	"strings"
	"sync"
	"time"

	"github.com/henrygd/beszel/agent/utils"
	"github.com/henrygd/beszel/internal/entities/system"
)

const (
	defaultPackageUpdatesInterval = time.Hour
	packageUpdatesTimeout         = 5 * time.Minute
	// pacmanSyncInterval limits how often checkupdates downloads fresh sync
	// databases. Checks in between reuse the last synced copy.
	pacmanSyncInterval = 12 * time.Hour
	// xbpsSyncInterval limits how often xbps-install fetches remote repository
	// data. Checks in between reuse the last fetched update list.
	xbpsSyncInterval = 12 * time.Hour
)

// packageUpdatesResult is the outcome of one package manager check.
type packageUpdatesResult struct {
	// counts is [total], [total, security] or, for apt with packages held back
	// by a phased rollout, [total, security, phased] pending package updates.
	counts   []uint16
	packages []system.PackageUpdate
	// securityKnown is true if packages carry per-package security flags.
	securityKnown bool
}

// packageUpdatesCache stores both the summary and details from the same check.
type packageUpdatesCache struct {
	Counts []uint16              `json:"counts"`
	Data   system.PackageUpdates `json:"data"`
}

type packageUpdatesCheck func(ctx context.Context) (packageUpdatesResult, error)

// packageUpdatesManager periodically checks the host package manager for pending
// updates in the background and caches the result, so checks never delay metrics.
type packageUpdatesManager struct {
	sync.Mutex
	name           string
	check          packageUpdatesCheck
	interval       time.Duration
	result         packageUpdatesResult
	checkedAt      time.Time
	running        bool
	cachePath      string
	refreshOnStart bool
}

// newPackageUpdatesManager returns nil if disabled or no supported package manager
// is found. Agents running in a container are skipped because the container's
// package database is not the host's. dataDir holds the package managers' per-user
// caches and state, which they cannot write to their usual locations as the agent user.
func newPackageUpdatesManager(dataDir string) *packageUpdatesManager {
	if runtime.GOOS != "linux" || runningInContainer() {
		return nil
	}
	interval, enabled := packageUpdatesInterval()
	if !enabled {
		return nil
	}
	name, check := detectPackageManager(dataDir)
	if check == nil {
		return nil
	}
	slog.Debug("Package updates", "manager", name, "interval", interval)
	return newPackageUpdatesManagerWithCheck(dataDir, name, check, interval)
}

func newPackageUpdatesManagerWithCheck(dataDir, name string, check packageUpdatesCheck, interval time.Duration) *packageUpdatesManager {
	pm := &packageUpdatesManager{name: name, check: check, interval: interval}
	if dataDir == "" {
		return pm
	}
	pm.cachePath = filepath.Join(dataDir, "package-updates.json")
	data, err := os.ReadFile(pm.cachePath)
	if err == nil {
		var cached packageUpdatesCache
		if err := json.Unmarshal(data, &cached); err != nil {
			slog.Debug("Could not decode package updates cache", "err", err)
		} else if cached.Data.Manager == name && cached.Data.CheckedAt > 0 && len(cached.Counts) > 0 {
			pm.result = packageUpdatesResult{
				counts: cached.Counts, packages: cached.Data.Packages, securityKnown: cached.Data.SecurityKnown,
			}
			pm.checkedAt = time.Unix(cached.Data.CheckedAt, 0)
			// Restored data is only a placeholder; still check right away.
			pm.refreshOnStart = true
		}
	} else if !errors.Is(err, os.ErrNotExist) {
		slog.Debug("Could not read package updates cache", "err", err)
	}
	return pm
}

// packageUpdatesInterval reads PACKAGE_UPDATES_INTERVAL as a Go duration such as
// "30m" or "6h". "0" disables checks. Invalid or negative values keep the default.
func packageUpdatesInterval() (interval time.Duration, enabled bool) {
	env, exists := utils.GetEnv("PACKAGE_UPDATES_INTERVAL")
	if !exists {
		return defaultPackageUpdatesInterval, true
	}
	duration, err := time.ParseDuration(env)
	switch {
	case err == nil && duration == 0:
		slog.Info("PACKAGE_UPDATES_INTERVAL", "duration", "disabled")
		return 0, false
	case err == nil && duration > 0:
		slog.Info("PACKAGE_UPDATES_INTERVAL", "duration", duration)
		return duration, true
	default:
		slog.Warn("Invalid PACKAGE_UPDATES_INTERVAL", "value", env)
		return defaultPackageUpdatesInterval, true
	}
}

// get returns the last cached counts and starts a background check if they are stale.
func (pm *packageUpdatesManager) get(now time.Time) []uint16 {
	pm.Lock()
	defer pm.Unlock()
	if !pm.running && (pm.refreshOnStart || pm.checkedAt.IsZero() || now.Sub(pm.checkedAt) >= pm.interval) {
		pm.running = true
		pm.refreshOnStart = false
		go pm.refresh()
	}
	return pm.result.counts
}

// list returns the per-package details of the last check. It never starts a check.
func (pm *packageUpdatesManager) list() system.PackageUpdates {
	pm.Lock()
	defer pm.Unlock()
	data := system.PackageUpdates{
		Manager:       pm.name,
		SecurityKnown: pm.result.securityKnown,
		Packages:      pm.result.packages,
	}
	if !pm.checkedAt.IsZero() {
		data.CheckedAt = pm.checkedAt.Unix()
	}
	return data
}

func (pm *packageUpdatesManager) refresh() {
	ctx, cancel := context.WithTimeout(context.Background(), packageUpdatesTimeout)
	defer cancel()
	result, err := pm.check(ctx)
	checkedAt := time.Now()
	if err != nil {
		slog.Debug("Package updates check failed", "err", err)
		result = packageUpdatesResult{}
		if pm.cachePath != "" {
			if err := os.Remove(pm.cachePath); err != nil && !errors.Is(err, os.ErrNotExist) {
				slog.Debug("Could not clear package updates cache", "err", err)
			}
		}
	} else if pm.cachePath != "" {
		if err := pm.saveCache(result, checkedAt); err != nil {
			slog.Debug("Could not save package updates cache", "err", err)
		}
	}
	pm.Lock()
	pm.result = result
	pm.checkedAt = checkedAt
	pm.running = false
	pm.Unlock()
}

// saveCache replaces the last result atomically so a shutdown during a check
// cannot leave a partially written file for the next agent.
func (pm *packageUpdatesManager) saveCache(result packageUpdatesResult, checkedAt time.Time) error {
	file, err := os.CreateTemp(filepath.Dir(pm.cachePath), ".package-updates-*")
	if err != nil {
		return err
	}
	defer os.Remove(file.Name())
	cache := packageUpdatesCache{
		Counts: result.counts,
		Data: system.PackageUpdates{
			Manager: pm.name, CheckedAt: checkedAt.Unix(), SecurityKnown: result.securityKnown, Packages: result.packages,
		},
	}
	encodeErr := json.NewEncoder(file).Encode(cache)
	if err := errors.Join(encodeErr, file.Close()); err != nil {
		return err
	}
	return os.Rename(file.Name(), pm.cachePath)
}

func runningInContainer() bool {
	for _, path := range []string{"/.dockerenv", "/run/.containerenv"} {
		if _, err := os.Stat(path); err == nil {
			return true
		}
	}
	return false
}

func detectPackageManager(dataDir string) (string, packageUpdatesCheck) {
	switch {
	// openSUSE's zypper-aptitude provides an apt-get wrapper around zypper, so
	// apt also requires the apt package in dpkg's database. dpkg alone is not
	// enough because openSUSE packages it too.
	case commandExists("apt-get") && exec.Command("dpkg-query", "-W", "apt").Run() == nil:
		return "apt", checkApt
	case commandExists("dnf"):
		return "dnf", newDnfCheck(dataDir)
	case commandExists("zypper"):
		return "zypper", newZypperCheck(dataDir)
	case commandExists("checkupdates"):
		return "pacman", newPacmanCheck(dataDir)
	case commandExists("apk"):
		return "apk", checkApk
	case commandExists("xbps-install"):
		return "xbps", newXbpsCheck()
	}
	return "", nil
}

func commandExists(name string) bool {
	_, err := exec.LookPath(name)
	return err == nil
}

// runPackageCommand runs a read-only package manager command and returns stdout.
// okCodes lists non-zero exit codes that still mean success.
func runPackageCommand(ctx context.Context, okCodes []int, name string, args ...string) (string, error) {
	return runPackageCommandEnv(ctx, nil, okCodes, name, args...)
}

// runPackageCommandEnv is runPackageCommand with extra environment variables.
func runPackageCommandEnv(ctx context.Context, env []string, okCodes []int, name string, args ...string) (string, error) {
	cmd := exec.CommandContext(ctx, name, args...)
	cmd.Env = append(os.Environ(), "LC_ALL=C")
	cmd.Env = append(cmd.Env, env...)
	// checkupdates is a shell script, so a timeout kills only the script and its
	// children can keep stdout open. WaitDelay stops Output from waiting on them.
	cmd.WaitDelay = 10 * time.Second
	out, err := cmd.Output()
	if exitErr, ok := errors.AsType[*exec.ExitError](err); ok {
		if slices.Contains(okCodes, exitErr.ExitCode()) {
			return string(out), nil
		}
		// include stderr so a failure says why, not just "exit status 1"
		if stderr := strings.TrimSpace(string(exitErr.Stderr)); stderr != "" {
			err = fmt.Errorf("%s: %w: %s", name, err, stderr)
		}
	}
	return string(out), err
}

// countSecurity returns the number of non-phased packages flagged as security
// updates. A package both flagged and held back by phasing is not installable.
func countSecurity(packages []system.PackageUpdate) (count uint16) {
	for _, pkg := range packages {
		if pkg.Security && !pkg.Phased {
			count++
		}
	}
	return count
}

// countInstallable returns the number of packages the package manager would
// install, excluding ones held back by a phased rollout.
func countInstallable(packages []system.PackageUpdate) (count uint16) {
	for _, pkg := range packages {
		if !pkg.Phased {
			count++
		}
	}
	return count
}

// aptCounts returns [installable, security], with the number of phased
// packages appended when there are any. The phased count lets the UI show the
// package list even when every pending update is held back by phasing.
func aptCounts(packages []system.PackageUpdate) []uint16 {
	counts := []uint16{countInstallable(packages), countSecurity(packages)}
	if phased := uint16(len(packages)) - counts[0]; phased > 0 {
		counts = append(counts, phased)
	}
	return counts
}

// checkApt simulates a full upgrade against the current package lists.
// It never refreshes the lists; apt-daily or the user does that. -V adds
// versions to the package lists, including the phasing deferral list.
func checkApt(ctx context.Context) (packageUpdatesResult, error) {
	out, err := runPackageCommand(ctx, nil, "apt-get", "-s", "-V", "dist-upgrade")
	if err != nil {
		return packageUpdatesResult{}, err
	}
	packages := parseAptSimulate(out)
	return packageUpdatesResult{
		counts:        aptCounts(packages),
		packages:      packages,
		securityKnown: true,
	}, nil
}

// newDnfCheck points dnf5's per-user state (log) and cache dirs into dataDir.
// They default to $HOME/.local/state and $HOME/.cache, and the agent user's home
// is usually /nonexistent. As non-root, dnf5 reads metadata from its own cache
// and copies the system cache there only when it has none, and with -C any copy
// counts as usable however old it is. So the copy is removed before each check
// to pick up the system metadata that dnf-makecache refreshes.
func newDnfCheck(dataDir string) packageUpdatesCheck {
	var env []string
	var userCacheDir string
	if dataDir != "" {
		cacheHome := filepath.Join(dataDir, "cache")
		env = []string{
			"XDG_STATE_HOME=" + filepath.Join(dataDir, "state"),
			"XDG_CACHE_HOME=" + cacheHome,
		}
		userCacheDir = filepath.Join(cacheHome, "libdnf5")
	}
	return func(ctx context.Context) (packageUpdatesResult, error) {
		if userCacheDir != "" {
			if err := os.RemoveAll(userCacheDir); err != nil {
				slog.Debug("Package updates: remove dnf5 cache", "err", err)
			}
		}
		return checkDnf(ctx, env)
	}
}

// checkDnf uses the system metadata cache only (-C), so it never downloads metadata.
// check-update lists only available versions, so installed versions come from rpm.
// --security is a check-update option and must follow the command: dnf5 rejects
// it before check-update.
func checkDnf(ctx context.Context, env []string) (packageUpdatesResult, error) {
	dnfArgs := []string{"-q", "-C"}
	out, err := runPackageCommandEnv(ctx, env, []int{100}, "dnf", append(dnfArgs, "check-update")...)
	if err != nil {
		// One unreadable repo (CloudLinux ELS tokens are root-only) fails the whole
		// list (#2928), so retry and skip the repos that cannot be loaded.
		dnfArgs = append(dnfArgs, "--setopt=skip_if_unavailable=True")
		var retryErr error
		out, retryErr = runPackageCommandEnv(ctx, env, []int{100}, "dnf", append(dnfArgs, "check-update")...)
		if retryErr != nil {
			return packageUpdatesResult{}, err
		}
		// If every repo was skipped, check-update also prints nothing and exits 0,
		// which would read as "no updates". Only trust it if some repo loaded.
		if len(parseDnfCheckUpdate(out)) == 0 && !dnfHasAvailablePackages(ctx, env, dnfArgs) {
			return packageUpdatesResult{}, err
		}
		slog.Warn("dnf skipped repos it could not load; their updates are not counted", "err", err)
	}
	packages := parseDnfCheckUpdate(out)
	result := packageUpdatesResult{packages: packages}

	if len(packages) > 0 {
		args := []string{"-q", "--qf", rpmInstalledQueryFormat}
		for _, pkg := range packages {
			args = append(args, pkg.Name)
		}
		// rpm exits non-zero if any package is not installed; keep what it printed
		out, _ = runPackageCommand(ctx, nil, "rpm", args...)
		installed := parseRpmInstalled(out)
		for i := range packages {
			packages[i].Current = installed[packages[i].Name]
		}
	}

	out, err = runPackageCommandEnv(ctx, env, []int{100}, "dnf", append(dnfArgs, "check-update", "--security")...)
	if err == nil {
		// --security lists the lowest version that fixes an advisory, which may be
		// older than the version check-update offers, so match on name.arch only
		security := make(map[string]struct{})
		for _, pkg := range parseDnfCheckUpdate(out) {
			security[pkg.Name] = struct{}{}
		}
		for i := range packages {
			_, packages[i].Security = security[packages[i].Name]
		}
		result.securityKnown = true
	}
	for i := range packages {
		packages[i].Name = trimRpmArch(packages[i].Name)
	}

	result.counts = []uint16{uint16(len(packages))}
	if result.securityKnown {
		result.counts = append(result.counts, countSecurity(packages))
	}
	return result, nil
}

// dnfHasAvailablePackages reports whether any enabled repo loaded from the cache.
// repoquery --available lists every package in the loaded repos, so it is empty
// only when nothing loaded.
func dnfHasAvailablePackages(ctx context.Context, env []string, dnfArgs []string) bool {
	out, err := runPackageCommandEnv(ctx, env, nil, "dnf", append(dnfArgs, "repoquery", "--available")...)
	return err == nil && strings.TrimSpace(out) != ""
}

// newZypperCheck lists package updates. Security updates come from patches, which
// zypper does not map to packages here, so only the security count is known.
// zypper rebuilds the solv cache from the raw metadata when it is missing or stale,
// which the agent user cannot do in /var/cache/zypp, so it keeps its own in dataDir.
func newZypperCheck(dataDir string) packageUpdatesCheck {
	args := []string{"--no-refresh", "-q"}
	if dataDir != "" {
		args = append(args, "--solv-cache-dir", filepath.Join(dataDir, "zypp-solv"))
	}
	return func(ctx context.Context) (packageUpdatesResult, error) {
		out, err := runPackageCommand(ctx, nil, "zypper", slices.Concat(args, []string{"list-updates"})...)
		if err != nil {
			return packageUpdatesResult{}, err
		}
		packages := parseZypperListUpdates(out)
		result := packageUpdatesResult{packages: packages, counts: []uint16{uint16(len(packages))}}
		out, err = runPackageCommand(ctx, nil, "zypper", slices.Concat(args, []string{"list-patches", "--category", "security"})...)
		if err == nil {
			result.counts = append(result.counts, parseZypperTable(out))
		}
		return result, nil
	}
}

// newPacmanCheck uses checkupdates (pacman-contrib), which syncs a private copy of
// the databases and never touches pacman's own. The copy lives in dataDir because
// the systemd unit's ProtectSystem=strict makes the default /tmp location read-only.
// It syncs every pacmanSyncInterval and uses the existing copy (-n) in between.
// Local upgrades show up right away since checkupdates links the live local DB.
// Exit code 2 means no updates.
func newPacmanCheck(dataDir string) packageUpdatesCheck {
	var env []string
	var syncDir string
	if dataDir != "" {
		dbPath := filepath.Join(dataDir, "checkup-db")
		env = []string{"CHECKUPDATES_DB=" + dbPath}
		syncDir = filepath.Join(dbPath, "sync")
	}
	// checks never overlap (packageUpdatesManager.running), so no lock is needed
	var lastSync time.Time
	return func(ctx context.Context) (packageUpdatesResult, error) {
		// -n with a missing database reports no updates rather than failing,
		// so always sync first and whenever the private copy is missing
		sync := lastSync.IsZero() || time.Since(lastSync) >= pacmanSyncInterval
		if !sync && syncDir != "" {
			if _, err := os.Stat(syncDir); err != nil {
				sync = true
			}
		}
		var args []string
		if !sync {
			args = append(args, "-n")
		}
		out, err := runPackageCommandEnv(ctx, env, []int{2}, "checkupdates", args...)
		if err != nil {
			return packageUpdatesResult{}, err
		}
		if sync {
			lastSync = time.Now()
		}
		packages := parsePacmanCheckUpdates(out)
		return packageUpdatesResult{counts: []uint16{uint16(len(packages))}, packages: packages}, nil
	}
}

func checkApk(ctx context.Context) (packageUpdatesResult, error) {
	out, err := runPackageCommand(ctx, nil, "apk", "--no-network", "-u", "list")
	if err != nil {
		return packageUpdatesResult{}, err
	}
	packages := parseApkUpgradable(out)
	return packageUpdatesResult{counts: []uint16{uint16(len(packages))}, packages: packages}, nil
}

// parseAptSimulate parses upgrades in `apt-get -s` output. Upgrade lines look like
// "Inst libc6 [2.35-0ubuntu3.4] (2.35-0ubuntu3.15 Ubuntu:22.04/jammy-updates, Ubuntu:22.04/jammy-security [arm64])".
// New dependencies have no "[old version]" and are skipped.
// Packages listed in the "deferred due to phasing" section are kept back by a
// phased rollout: they are marked Phased and, if apt nevertheless prints an
// Inst line for them, stay the single entry so the count can exclude them.
// With -V the section lists "name (current => available)" per line; without it,
// only names.
func parseAptSimulate(out string) (packages []system.PackageUpdate) {
	var deferred []system.PackageUpdate
	inDeferred := false
	scanner := bufio.NewScanner(strings.NewReader(out))
	for scanner.Scan() {
		line := scanner.Text()
		if inDeferred {
			// the list is indented; any non-indented non-blank line ends the section
			if !strings.HasPrefix(line, " ") {
				inDeferred = false
			} else {
				deferred = append(deferred, parseAptDeferredLine(line)...)
				continue
			}
		}
		if strings.HasPrefix(line, "The following upgrades have been deferred due to phasing:") {
			inDeferred = true
			continue
		}
		fields := strings.Fields(line)
		if len(fields) < 4 || fields[0] != "Inst" || !strings.HasPrefix(fields[2], "[") || !strings.HasPrefix(fields[3], "(") {
			continue
		}
		pkg := system.PackageUpdate{
			Name:      fields[1],
			Current:   strings.Trim(fields[2], "[]"),
			Available: strings.TrimPrefix(fields[3], "("),
		}
		start := strings.IndexByte(line, '(')
		end := strings.IndexByte(line, ')')
		pkg.Security = start >= 0 && end > start && strings.Contains(line[start:end], "-security")
		packages = append(packages, pkg)
	}
	// each deferred package is either merged into its own Inst line or appended
	for _, d := range deferred {
		if i := slices.IndexFunc(packages, func(pkg system.PackageUpdate) bool { return pkg.Name == d.Name }); i >= 0 {
			packages[i].Phased = true
			continue
		}
		packages = append(packages, d)
	}
	return packages
}

// parseAptDeferredLine parses one line of apt's phasing deferral list: either
// "name (current => available)", as printed with -V, or a list of names.
func parseAptDeferredLine(line string) []system.PackageUpdate {
	trimmed := strings.TrimSpace(line)
	if name, versions, ok := strings.Cut(trimmed, " ("); ok {
		current, available, ok := strings.Cut(strings.TrimSuffix(versions, ")"), " => ")
		if ok {
			return []system.PackageUpdate{{Name: name, Current: current, Available: available, Phased: true}}
		}
	}
	names := strings.Fields(trimmed)
	pkgs := make([]system.PackageUpdate, 0, len(names))
	for _, name := range names {
		pkgs = append(pkgs, system.PackageUpdate{Name: name, Phased: true})
	}
	return pkgs
}

// parseDnfCheckUpdate parses "name.arch version repo" lines, stopping at the
// obsoletes section so obsoleted packages are not listed twice. Names keep the
// arch so they can be matched with rpm output. dnf4 wraps a long name.arch onto
// its own line, with the version and repo on the next line.
func parseDnfCheckUpdate(out string) (packages []system.PackageUpdate) {
	var wrappedName string
	scanner := bufio.NewScanner(strings.NewReader(out))
	for scanner.Scan() {
		line := scanner.Text()
		if strings.HasPrefix(line, "Obsoleting") {
			break
		}
		fields := strings.Fields(line)
		if wrappedName != "" && len(fields) == 2 {
			fields = []string{wrappedName, fields[0], fields[1]}
		}
		wrappedName = ""
		switch {
		case len(fields) == 3 && strings.Contains(fields[0], "."):
			packages = append(packages, system.PackageUpdate{Name: fields[0], Available: fields[1]})
		case len(fields) == 1 && strings.Contains(fields[0], ".") && !strings.HasPrefix(line, " "):
			wrappedName = fields[0]
		}
	}
	return packages
}

// rpmInstalledQueryFormat prints "name.arch [epoch:]version-release", matching
// the version format of dnf check-update.
const rpmInstalledQueryFormat = `%{NAME}.%{ARCH} %|EPOCH?{%{EPOCH}:}:{}|%{VERSION}-%{RELEASE}\n`

// parseRpmInstalled maps name.arch to its installed version. For packages with
// several installed versions, such as kernels, the last one listed wins.
func parseRpmInstalled(out string) map[string]string {
	installed := make(map[string]string)
	scanner := bufio.NewScanner(strings.NewReader(out))
	for scanner.Scan() {
		// "package foo.x86_64 is not installed" has more than two fields
		if fields := strings.Fields(scanner.Text()); len(fields) == 2 {
			installed[fields[0]] = fields[1]
		}
	}
	return installed
}

// trimRpmArch removes the ".arch" suffix from a dnf package name.
func trimRpmArch(name string) string {
	if i := strings.LastIndexByte(name, '.'); i > 0 {
		return name[:i]
	}
	return name
}

// parseZypperTable counts the data rows of a zypper table (the lines after the
// "---+---" separator).
func parseZypperTable(out string) (count uint16) {
	inTable := false
	scanner := bufio.NewScanner(strings.NewReader(out))
	for scanner.Scan() {
		line := scanner.Text()
		switch {
		case !inTable:
			inTable = strings.HasPrefix(line, "--") && strings.Contains(line, "-+-")
		case strings.Contains(line, "|"):
			count++
		default:
			return count
		}
	}
	return count
}

// parseZypperListUpdates parses the `zypper list-updates` table, locating the
// columns by their header names.
func parseZypperListUpdates(out string) (packages []system.PackageUpdate) {
	nameCol, currentCol, availableCol := -1, -1, -1
	var header []string
	inTable := false
	scanner := bufio.NewScanner(strings.NewReader(out))
	for scanner.Scan() {
		line := scanner.Text()
		switch {
		case !inTable && strings.HasPrefix(line, "--") && strings.Contains(line, "-+-"):
			for i, col := range header {
				switch strings.TrimSpace(col) {
				case "Name":
					nameCol = i
				case "Current Version":
					currentCol = i
				case "Available Version":
					availableCol = i
				}
			}
			if nameCol < 0 || availableCol < 0 {
				return nil
			}
			inTable = true
		case !inTable:
			header = strings.Split(line, "|")
		case strings.Contains(line, "|"):
			cols := strings.Split(line, "|")
			if len(cols) != len(header) {
				continue
			}
			pkg := system.PackageUpdate{
				Name:      strings.TrimSpace(cols[nameCol]),
				Available: strings.TrimSpace(cols[availableCol]),
			}
			if currentCol >= 0 {
				pkg.Current = strings.TrimSpace(cols[currentCol])
			}
			packages = append(packages, pkg)
		default:
			return packages
		}
	}
	return packages
}

// parsePacmanCheckUpdates parses "name old -> new" lines.
func parsePacmanCheckUpdates(out string) (packages []system.PackageUpdate) {
	scanner := bufio.NewScanner(strings.NewReader(out))
	for scanner.Scan() {
		fields := strings.Fields(scanner.Text())
		if len(fields) >= 4 && fields[2] == "->" {
			packages = append(packages, system.PackageUpdate{Name: fields[0], Current: fields[1], Available: fields[3]})
		}
	}
	return packages
}

// parseApkUpgradable parses lines of `apk -u list`, which look like
// "musl-1.2.5-r3 aarch64 {musl} (MIT) [upgradable from: musl-1.2.5-r0]".
func parseApkUpgradable(out string) (packages []system.PackageUpdate) {
	const marker = "[upgradable from:"
	scanner := bufio.NewScanner(strings.NewReader(out))
	for scanner.Scan() {
		line := scanner.Text()
		i := strings.Index(line, marker)
		fields := strings.Fields(line)
		if i < 0 || len(fields) == 0 {
			continue
		}
		name, available := splitApkNameVersion(fields[0])
		_, current := splitApkNameVersion(strings.TrimSuffix(strings.TrimSpace(line[i+len(marker):]), "]"))
		packages = append(packages, system.PackageUpdate{Name: name, Current: current, Available: available})
	}
	return packages
}

// splitApkNameVersion splits "name-version-rN" into name and "version-rN".
// Names may contain dashes, but versions do not.
func splitApkNameVersion(s string) (name, version string) {
	rel := strings.LastIndexByte(s, '-')
	if rel <= 0 || !strings.HasPrefix(s[rel+1:], "r") {
		return s, ""
	}
	ver := strings.LastIndexByte(s[:rel], '-')
	if ver <= 0 {
		return s, ""
	}
	return s[:ver], s[ver+1:]
}

// newXbpsCheck fetches remote repository data into memory (-M) every
// xbpsSyncInterval. The system's on-disk copy is only refreshed by xbps-install -S,
// so it is often stale, and xbps cannot keep the fetched data. Checks in between
// reuse the last fetched update list and drop packages whose installed version
// changed since, so local upgrades show up right away. xbps has no security
// metadata, so the security count is omitted.
func newXbpsCheck() packageUpdatesCheck {
	// checks never overlap (packageUpdatesManager.running), so no lock is needed
	var lastSync time.Time
	var synced []system.PackageUpdate
	return func(ctx context.Context) (packageUpdatesResult, error) {
		sync := lastSync.IsZero() || time.Since(lastSync) >= xbpsSyncInterval
		var updates []system.PackageUpdate
		if sync {
			out, err := runPackageCommand(ctx, nil, "xbps-install", "-Mun")
			if err != nil {
				return packageUpdatesResult{}, err
			}
			updates = parseXbpsSimulate(out)
		}
		out, err := runPackageCommand(ctx, nil, "xbps-query", "-l")
		if err != nil {
			return packageUpdatesResult{}, err
		}
		installed := parseXbpsInstalled(out)
		if sync {
			for i := range updates {
				updates[i].Current = installed[updates[i].Name]
			}
			synced = updates
			lastSync = time.Now()
		}
		var packages []system.PackageUpdate
		for _, pkg := range synced {
			// skip packages upgraded or removed since the last sync
			if ver, ok := installed[pkg.Name]; ok && ver == pkg.Current {
				packages = append(packages, pkg)
			}
		}
		return packageUpdatesResult{counts: []uint16{uint16(len(packages))}, packages: packages}, nil
	}
}

// parseXbpsSimulate parses upgrades in `xbps-install -Mun` output. Upgrade lines look like
// "libgbm-26.2.4_1 update x86_64 https://void.sakamoto.pl/current 18488 6762"
func parseXbpsSimulate(out string) (packages []system.PackageUpdate) {
	scanner := bufio.NewScanner(strings.NewReader(out))
	for scanner.Scan() {
		line := scanner.Text()
		fields := strings.Fields(line)
		if len(fields) < 2 || fields[1] != "update" {
			continue
		}
		name, ver := parseXbpsNameVersion(fields[0])
		packages = append(packages, system.PackageUpdate{Name: name, Available: ver})
	}
	return packages
}

// parseXbpsInstalled maps package names to installed versions from `xbps-query -l`
// output. Lines look like "ii xbps-0.60.7_1 XBPS package system utilities".
func parseXbpsInstalled(out string) map[string]string {
	installed := make(map[string]string)
	scanner := bufio.NewScanner(strings.NewReader(out))
	for scanner.Scan() {
		fields := strings.Fields(scanner.Text())
		if len(fields) < 2 {
			continue
		}
		name, ver := parseXbpsNameVersion(fields[1])
		installed[name] = ver
	}
	return installed
}

// parseXbpsNameVersion splits name-version to tuple (name, version)
// Names may contain dashes, but versions do not.
func parseXbpsNameVersion(s string) (name, ver string) {
	i := strings.LastIndexByte(s, '-')
	if i < 0 {
		return s, ""
	}
	return s[:i], s[i+1:]
}
