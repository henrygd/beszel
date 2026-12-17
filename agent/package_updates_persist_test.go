//go:build testing

package agent

import (
	"context"
	"errors"
	"fmt"
	"os"
	"path/filepath"
	"testing"
	"time"

	"github.com/henrygd/beszel/internal/entities/system"
	"github.com/stretchr/testify/assert"
	"github.com/stretchr/testify/require"
)

// waitPackageCheck blocks until the manager's background check finishes.
func waitPackageCheck(t *testing.T, pm *packageUpdatesManager) {
	t.Helper()
	require.Eventually(t, func() bool {
		pm.Lock()
		defer pm.Unlock()
		return !pm.running
	}, 5*time.Second, time.Millisecond)
}

func TestPackageUpdatesPersistAndRestore(t *testing.T) {
	dataDir := t.TempDir()
	packages := []system.PackageUpdate{{Name: "libc6", Current: "1", Available: "2", Security: true}}
	result := packageUpdatesResult{counts: []uint16{3, 1}, packages: packages, securityKnown: true}

	pm := &packageUpdatesManager{
		name:     "apt",
		dataDir:  dataDir,
		interval: time.Hour,
		check: func(context.Context) (packageUpdatesResult, error) {
			return result, nil
		},
	}

	// first check runs and saves its result to the data dir
	assert.Nil(t, pm.get(time.Now()))
	file := filepath.Join(dataDir, packageUpdatesFileName)
	require.Eventually(t, func() bool {
		_, err := os.Stat(file)
		return err == nil
	}, 5*time.Second, time.Millisecond)
	fileData, err := os.ReadFile(file)
	require.NoError(t, err)
	assert.NotEmpty(t, fileData)

	// a new manager over the same data dir reports the persisted result right
	// after a restart, before its own check has finished
	checkedAt := pm.list().CheckedAt
	calls := make(chan struct{}, 10)
	pm2 := &packageUpdatesManager{
		name:     "apt",
		dataDir:  dataDir,
		interval: time.Hour,
		check: func(context.Context) (packageUpdatesResult, error) {
			calls <- struct{}{}
			return packageUpdatesResult{
				counts:   []uint16{4},
				packages: []system.PackageUpdate{{Name: "linux", Available: "6.2"}},
			}, nil
		},
	}
	pm2.restore()
	assert.Equal(t, []uint16{3, 1}, pm2.get(time.Now()))
	list := pm2.list()
	assert.Equal(t, "apt", list.Manager)
	assert.True(t, list.SecurityKnown)
	assert.Equal(t, packages, list.Packages)
	assert.Equal(t, checkedAt, list.CheckedAt)

	// the restored result does not suppress the fresh check, which then
	// replaces the persisted data
	waitPackageCheck(t, pm2)
	assert.Len(t, calls, 1)
	assert.Equal(t, []uint16{4}, pm2.get(time.Now()))
	assert.Equal(t, []system.PackageUpdate{{Name: "linux", Available: "6.2"}}, pm2.list().Packages)
	assert.GreaterOrEqual(t, pm2.list().CheckedAt, checkedAt)
}

func TestPackageUpdatesRestoreSkipsBadFile(t *testing.T) {
	for _, tt := range []struct {
		name    string
		content string
	}{
		{"corrupt json", "{not json"},
		{"wrong manager", `{"manager":"dnf","checkedAt":1700000000,"counts":[9]}`},
		{"stale result", `{"manager":"apt","checkedAt":1700000000,"counts":[9]}`},
	} {
		t.Run(tt.name, func(t *testing.T) {
			dataDir := t.TempDir()
			require.NoError(t, os.WriteFile(filepath.Join(dataDir, packageUpdatesFileName), []byte(tt.content), 0o644))
			pm := &packageUpdatesManager{name: "apt", dataDir: dataDir, interval: time.Hour}
			pm.restore()
			assert.Nil(t, pm.result.counts)
			assert.Nil(t, pm.result.packages)
			assert.True(t, pm.checkedAt.IsZero())
			assert.False(t, pm.restored)
		})
	}

	t.Run("missing file", func(t *testing.T) {
		pm := &packageUpdatesManager{name: "apt", dataDir: t.TempDir(), interval: time.Hour}
		pm.restore()
		assert.Nil(t, pm.result.counts)
		assert.True(t, pm.checkedAt.IsZero())
		assert.False(t, pm.restored)
	})

	t.Run("empty data dir", func(t *testing.T) {
		pm := &packageUpdatesManager{name: "apt", interval: time.Hour}
		pm.restore()
		assert.Nil(t, pm.result.counts)
	})
}

func TestPackageUpdatesFailedCheckKeepsSavedResult(t *testing.T) {
	dataDir := t.TempDir()
	before := []byte(fmt.Sprintf(`{"manager":"apt","checkedAt":%d,"counts":[3,1],"securityKnown":true,"packages":[{"name":"libc6","available":"2","security":true}]}`, time.Now().Unix()))
	require.NoError(t, os.WriteFile(filepath.Join(dataDir, packageUpdatesFileName), before, 0o644))

	pm := &packageUpdatesManager{
		name:     "apt",
		dataDir:  dataDir,
		interval: time.Hour,
		check: func(context.Context) (packageUpdatesResult, error) {
			return packageUpdatesResult{}, errors.New("boom")
		},
	}
	pm.restore()
	assert.Equal(t, []uint16{3, 1}, pm.get(time.Now()))
	waitPackageCheck(t, pm)

	// the failed check did not overwrite the saved good result
	after, err := os.ReadFile(filepath.Join(dataDir, packageUpdatesFileName))
	require.NoError(t, err)
	assert.Equal(t, before, after)
}
