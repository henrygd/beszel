package agent

import (
	"bufio"
	"context"
	"log/slog"
	"os"
	"os/exec"
	"strings"
	"time"
	"unicode"

	"github.com/henrygd/beszel/internal/entities/system"
)

// openbsdPkgInterval limits how often pkg_add fetches the package index.
// syspatch(8) is checked on every interval since its index is small.
const openbsdPkgInterval = 6 * time.Hour

// newOpenBSDCheck reports pending syspatch(8) errata (counted as security updates)
// and package updates from `pkg_add -u -n`. Both need root: as another user they
// run through `doas -n` when a matching doas.conf(5) rule exists, for example:
//
//	permit nopass _beszel as root cmd /usr/sbin/syspatch args -c
//	permit nopass _beszel as root cmd /usr/sbin/pkg_add args -u -n -I -x
func newOpenBSDCheck() packageUpdatesCheck {
	// checks never overlap (packageUpdatesManager.running), so no lock is needed
	var lastPkg time.Time
	var pkgs []system.PackageUpdate
	return func(ctx context.Context) (packageUpdatesResult, error) {
		out, err := runOpenBSDPrivileged(ctx, "/usr/sbin/syspatch", "-c")
		if err != nil {
			return packageUpdatesResult{}, err
		}
		packages := parseSyspatchCheck(out)
		if lastPkg.IsZero() || time.Since(lastPkg) >= openbsdPkgInterval {
			if out, err := runOpenBSDPrivileged(ctx, "/usr/sbin/pkg_add", "-u", "-n", "-I", "-x"); err == nil {
				pkgs = parsePkgAddUpdates(out)
				lastPkg = time.Now()
			} else {
				slog.Debug("pkg_add -u -n", "err", err)
			}
		}
		packages = append(packages, pkgs...)
		return packageUpdatesResult{
			counts:        []uint16{uint16(len(packages)), countSecurity(packages)},
			packages:      packages,
			securityKnown: true,
		}, nil
	}
}

// runOpenBSDPrivileged runs a command directly as root, otherwise through doas -n.
func runOpenBSDPrivileged(ctx context.Context, name string, args ...string) (string, error) {
	if os.Geteuid() != 0 {
		if doas, err := exec.LookPath("doas"); err == nil {
			return runPackageCommand(ctx, nil, doas, append([]string{"-n", name}, args...)...)
		}
	}
	return runPackageCommand(ctx, nil, name, args...)
}

// parseSyspatchCheck parses `syspatch -c`: one missing errata patch per line.
func parseSyspatchCheck(out string) (packages []system.PackageUpdate) {
	scanner := bufio.NewScanner(strings.NewReader(out))
	for scanner.Scan() {
		if patch := strings.TrimSpace(scanner.Text()); patch != "" && !strings.ContainsAny(patch, " \t") {
			packages = append(packages, system.PackageUpdate{Name: "syspatch " + patch, Available: patch, Security: true})
		}
	}
	return packages
}

// parsePkgAddUpdates parses `pkg_add -u -n` lines such as "haproxy-3.2.20->3.2.23: ok"
// or "vim-9.1.1-no_x11->9.1.2-no_x11". Entries where only the signature changes are skipped.
func parsePkgAddUpdates(out string) (packages []system.PackageUpdate) {
	seen := make(map[string]bool)
	scanner := bufio.NewScanner(strings.NewReader(out))
	for scanner.Scan() {
		old, newPart, found := strings.Cut(strings.TrimSpace(scanner.Text()), "->")
		if !found || strings.ContainsAny(old, " \t") {
			continue
		}
		fields := strings.FieldsFunc(newPart, func(r rune) bool { return r == ' ' || r == ':' || r == '\t' || r == ',' })
		if len(fields) == 0 {
			continue
		}
		available := fields[0]
		name, current := splitOpenBSDPkgName(old)
		if name == "" || current == "" || current == available || seen[name] {
			continue
		}
		seen[name] = true
		packages = append(packages, system.PackageUpdate{Name: name, Current: current, Available: available})
	}
	return packages
}

// splitOpenBSDPkgName splits "name-1.2.3p0-flavor" into stem and version: the
// version starts at the first dash followed by a digit (packages-specs(7)).
func splitOpenBSDPkgName(pkg string) (string, string) {
	for i := 0; i < len(pkg)-1; i++ {
		if pkg[i] == '-' && unicode.IsDigit(rune(pkg[i+1])) {
			return pkg[:i], pkg[i+1:]
		}
	}
	return "", ""
}
