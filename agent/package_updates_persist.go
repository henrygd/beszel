package agent

import (
	"encoding/json"
	"log/slog"
	"os"
	"path/filepath"
	"time"

	"github.com/henrygd/beszel/internal/entities/system"
)

// packageUpdatesFileName is the file in the agent's data dir that holds the
// last successful package check.
const packageUpdatesFileName = "package-updates.json"

// persistedPackageUpdates is the on-disk form of the last successful check. The
// agent restores it on start so the first update after a restart already
// carries the previous counts while a new check runs.
type persistedPackageUpdates struct {
	Manager       string                 `json:"manager"`
	CheckedAt     int64                  `json:"checkedAt"`
	Counts        []uint16               `json:"counts,omitempty"`
	SecurityKnown bool                   `json:"securityKnown,omitempty"`
	Packages      []system.PackageUpdate `json:"packages,omitempty"`
}

// restore loads the persisted result of the last successful check, if the file
// exists and was written for the same package manager. Any error leaves the
// manager as if the file did not exist.
func (pm *packageUpdatesManager) restore() {
	if pm.dataDir == "" {
		return
	}
	data, err := os.ReadFile(filepath.Join(pm.dataDir, packageUpdatesFileName))
	if err != nil {
		return
	}
	var p persistedPackageUpdates
	if err := json.Unmarshal(data, &p); err != nil {
		return
	}
	if p.Manager != pm.name {
		return
	}
	// Skip results that are clearly stale: without a limit an agent that was
	// stopped for weeks, or whose checks keep failing, would restore counts it
	// had already dropped until the next check finishes.
	maxAge := max(24*time.Hour, 2*pm.interval)
	if time.Since(time.Unix(p.CheckedAt, 0)) > maxAge {
		return
	}
	pm.result = packageUpdatesResult{
		counts:        p.Counts,
		packages:      p.Packages,
		securityKnown: p.SecurityKnown,
	}
	pm.checkedAt = time.Unix(p.CheckedAt, 0)
	// the persisted result is stale, so the next get still starts a fresh check
	pm.restored = true
}

// persist saves a successful check to the data dir. It is best effort: the
// file is only read after the next restart and a failed write is dropped.
func (pm *packageUpdatesManager) persist(result packageUpdatesResult, checkedAt time.Time) {
	if pm.dataDir == "" {
		return
	}
	data, err := json.Marshal(persistedPackageUpdates{
		Manager:       pm.name,
		CheckedAt:     checkedAt.Unix(),
		Counts:        result.counts,
		SecurityKnown: result.securityKnown,
		Packages:      result.packages,
	})
	if err != nil {
		return
	}
	// Write to a temp file and rename so a crash or kill mid-write cannot
	// leave a truncated file that discards the last good result.
	path := filepath.Join(pm.dataDir, packageUpdatesFileName)
	tmp := path + ".tmp"
	if err := os.WriteFile(tmp, data, 0o644); err != nil {
		slog.Debug("Package updates result could not be saved", "err", err)
		return
	}
	if err := os.Rename(tmp, path); err != nil {
		slog.Debug("Package updates result could not be saved", "err", err)
	}
}
