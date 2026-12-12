package agent

import (
	"context"
	"encoding/json"
	"os"
	"path/filepath"
	"strings"
	"time"

	"github.com/henrygd/beszel/internal/entities/system"
)

// defaultWindowsUpdatesInterval is the default time between Windows Update
// searches. A search asks the update service and can take a minute, so it runs
// less often than the Linux checks, which only read local package databases.
const defaultWindowsUpdatesInterval = 6 * time.Hour

const (
	// Windows Update category IDs. They are the same in every display language.
	wuaCategorySecurityUpdates   = "0fa1201d-4330-4fa8-8ae9-b877473b6441"
	wuaCategoryDefinitionUpdates = "e0789628-ce08-4437-be74-2495b842f43b"
)

// windowsUpdateScript lists pending software updates through the Windows Update
// Agent COM API. It only searches: nothing is downloaded or installed. Drivers
// are left out by the search criteria.
const windowsUpdateScript = `$ErrorActionPreference = 'Stop'
[Console]::OutputEncoding = [System.Text.Encoding]::UTF8
$searcher = (New-Object -ComObject Microsoft.Update.Session).CreateUpdateSearcher()
$found = $searcher.Search("IsInstalled=0 and IsHidden=0 and Type='Software'")
$updates = @(foreach ($u in $found.Updates) {
  [pscustomobject]@{
    title    = [string]$u.Title
    kb       = [string](@($u.KBArticleIDs) | Select-Object -First 1)
    severity = [string]$u.MsrcSeverity
    cats     = @($u.Categories | ForEach-Object { [string]$_.CategoryID })
  }
})
ConvertTo-Json -InputObject $updates -Compress -Depth 3`

// windowsUpdate is one entry of the JSON printed by windowsUpdateScript.
type windowsUpdate struct {
	Title    string   `json:"title"`
	KB       string   `json:"kb"`
	Severity string   `json:"severity"`
	Cats     []string `json:"cats"`
}

// checkWindowsUpdate asks the Windows Update Agent for pending software updates.
func checkWindowsUpdate(ctx context.Context) (packageUpdatesResult, error) {
	out, err := runPackageCommand(ctx, nil, windowsPowerShellPath(),
		"-NoProfile", "-NonInteractive", "-ExecutionPolicy", "Bypass", "-Command", windowsUpdateScript)
	if err != nil {
		return packageUpdatesResult{}, err
	}
	packages, err := parseWindowsUpdates(out)
	if err != nil {
		return packageUpdatesResult{}, err
	}
	return packageUpdatesResult{
		counts:        []uint16{uint16(len(packages)), countSecurity(packages)},
		packages:      packages,
		securityKnown: true,
	}, nil
}

// windowsPowerShellPath returns the full path of Windows PowerShell, which ships
// with every supported Windows version, so the check does not depend on PATH.
func windowsPowerShellPath() string {
	root := os.Getenv("SystemRoot")
	if root == "" {
		root = `C:\Windows`
	}
	return filepath.Join(root, "System32", "WindowsPowerShell", "v1.0", "powershell.exe")
}

// parseWindowsUpdates converts the JSON printed by windowsUpdateScript.
// Antivirus definition updates are skipped: they arrive several times a day and
// install on their own, so they would keep every system at one pending update.
// An update counts as a security update if it is in the Security Updates
// category or carries an MSRC severity rating.
func parseWindowsUpdates(out string) ([]system.PackageUpdate, error) {
	out = strings.TrimSpace(strings.TrimPrefix(strings.TrimSpace(out), "\ufeff"))
	if out == "" {
		return nil, nil
	}
	var updates []windowsUpdate
	if err := json.Unmarshal([]byte(out), &updates); err != nil {
		return nil, err
	}
	packages := make([]system.PackageUpdate, 0, len(updates))
	for _, update := range updates {
		title := strings.TrimSpace(update.Title)
		if title == "" {
			continue
		}
		security := strings.TrimSpace(update.Severity) != ""
		definition := false
		for _, category := range update.Cats {
			switch strings.ToLower(strings.TrimSpace(category)) {
			case wuaCategorySecurityUpdates:
				security = true
			case wuaCategoryDefinitionUpdates:
				definition = true
			}
		}
		if definition {
			continue
		}
		// Windows updates have no version to compare, so the KB article number
		// stands in for the available version.
		available := "-"
		if kb := strings.TrimSpace(update.KB); kb != "" {
			available = "KB" + strings.TrimPrefix(strings.ToUpper(kb), "KB")
		}
		packages = append(packages, system.PackageUpdate{
			Name:      title,
			Available: available,
			Security:  security,
		})
	}
	return packages, nil
}
