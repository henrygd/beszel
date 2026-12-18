package systems

import (
	"database/sql"
	"errors"
	"fmt"
	"time"

	"ganigeorgiev.com/pocketbase/dbx"
	"ganigeorgiev.com/pocketbase/pocketbase/core"
	"github.com/henrygd/beszel"
	"github.com/henrygd/beszel/internal/entities/system"
	"github.com/henrygd/beszel/internal/entities/zfs"
	"github.com/henrygd/beszel/internal/hub/utils"
)

var errIncompleteZfsData = errors.New("incomplete ZFS pool inventory")

type zfsFetchState struct {
	LastAttempt int64
	Successful  bool
}

func (sys *System) supportsZfsData() bool {
	return sys.getAgentVersion().GTE(beszel.MinVersionZfsData)
}

// FetchAndSaveZfsPools fetches ZFS detail data from the agent and saves it to
// the database. force bypasses the agent's detail cache for manual refreshes.
func (sys *System) FetchAndSaveZfsPools(force bool) error {
	zfsData, err := sys.FetchZfsDataFromAgent(force)
	if err != nil {
		sys.recordZfsFetchResult(err, 0)
		return err
	}
	// Same as the SMART fetch: the system may be gone by the time the agent answers.
	if err := sys.contextErr(); err != nil {
		return err
	}
	// As with SMART: a panic while saving still records a failed fetch.
	err = utils.SafeCall("zfs save", func() error { return sys.saveZfsPools(zfsData) })
	if sys.contextErr() != nil {
		return err
	}
	poolCount := 0
	if zfsData != nil {
		poolCount = len(zfsData.Pools)
	}
	sys.recordZfsFetchResult(err, poolCount)
	return err
}

// recordZfsFetchResult stores a cooldown entry for the ZFS interval and marks
// whether the last fetch produced any pools, so failed setup can retry on reconnect.
func (sys *System) recordZfsFetchResult(err error, poolCount int) {
	if sys.manager == nil {
		return
	}
	interval := sys.zfsFetchInterval()
	success := err == nil && poolCount > 0
	if sys.manager.hub != nil {
		sys.manager.hub.Logger().Info("ZFS fetch result", "system", sys.Id, "success", success, "pools", poolCount, "interval", interval.String(), "err", err)
	}
	sys.manager.zfsFetchMap.Set(sys.Id, zfsFetchState{LastAttempt: time.Now().UnixMilli(), Successful: success}, interval+time.Minute)
}

// shouldFetchZfs returns true when there is no active ZFS cooldown entry for this system.
func (sys *System) shouldFetchZfs() bool {
	if sys.manager == nil {
		return true
	}
	state, ok := sys.manager.zfsFetchMap.GetOk(sys.Id)
	if !ok {
		return true
	}
	return !time.UnixMilli(state.LastAttempt).Add(sys.zfsFetchInterval()).After(time.Now())
}

// zfsFetchInterval returns the agent-provided ZFS interval or the default when unset.
func (sys *System) zfsFetchInterval() time.Duration {
	if sys.zfsInterval > 0 {
		return sys.zfsInterval
	}
	return time.Hour
}

// startBackgroundZfsFetch fetches and stores ZFS pool data without blocking the
// update loop, recovering from panics for the same reason as the SMART fetch.
func (sys *System) startBackgroundZfsFetch() {
	utils.SafeGo("zfs fetch", func() {
		defer sys.zfsFetching.Store(false)
		_ = sys.FetchAndSaveZfsPools(false)
	})
}

// saveZfsPools saves ZFS pool detail data to the zfs_pools collection and
// removes records for pools no longer reported by a complete agent inventory.
func (sys *System) saveZfsPools(zfsData *zfs.ZfsData) error {
	if zfsData == nil || (!zfsData.CanRefreshPool("zfs") && !zfsData.CanRefreshPool("b:")) {
		return errIncompleteZfsData
	}

	hub := sys.manager.hub
	collection, err := hub.FindCachedCollectionByNameOrId("zfs_pools")
	if err != nil {
		return err
	}

	err = hub.RunInTransaction(func(txApp core.App) error {
		alive := make(map[string]bool, len(zfsData.Pools))
		for _, pool := range zfsData.Pools {
			if pool == nil || !zfsData.CanRefreshPool(pool.Name) {
				continue
			}
			alive[pool.Name] = true
			if err := sys.upsertZfsPoolRecord(txApp, collection, pool); err != nil {
				return err
			}
		}

		existing, err := txApp.FindRecordsByFilter(
			collection,
			"system={:system}",
			"", 0, 0,
			dbx.Params{"system": sys.Id},
		)
		if err != nil {
			return err
		}
		for _, record := range existing {
			if name := record.GetString("name"); zfsData.CanRefreshPool(name) && !alive[name] {
				if err := txApp.Delete(record); err != nil {
					return err
				}
			}
		}
		return nil
	})
	if err != nil {
		return err
	}
	// Report partial failure only after committing healthy backend updates.
	if !zfsData.Complete {
		return errIncompleteZfsData
	}
	return nil
}

func (sys *System) upsertZfsPoolRecord(app core.App, collection *core.Collection, pool *zfs.PoolDetail) error {
	recordID := MakeStableHashId(sys.Id, pool.Name)

	record, err := app.FindRecordById(collection, recordID)
	if err != nil {
		if !errors.Is(err, sql.ErrNoRows) {
			return err
		}
		record = core.NewRecord(collection)
		record.Set("id", recordID)
	} else if record.GetString("system") != sys.Id {
		// ID collision with another system's pool: never take it over.
		return nil
	}

	record.Set("system", sys.Id)
	record.Set("name", pool.Name)
	record.Set("display_name", pool.DisplayName)
	record.Set("health", pool.Health)
	record.Set("status", pool.Status)
	record.Set("size", pool.Size)
	record.Set("alloc", pool.Alloc)
	record.Set("free", pool.Free)
	record.Set("raw", pool.Raw)
	record.Set("scrub", pool.Scrub)
	record.Set("vdevs", pool.Vdevs)
	record.Set("datasets", pool.Datasets)
	record.Set("details_updated", time.Now().UTC())

	return app.SaveNoValidate(record)
}

// syncZfsPoolHealth persists newly discovered pools and health transitions from
// regular system samples. Detailed fields remain owned by the hourly refresh.
func (sys *System) syncZfsPoolHealth(app core.App, pools map[string]*system.ZfsPool) error {
	if len(pools) == 0 {
		return nil
	}
	collection, err := app.FindCachedCollectionByNameOrId("zfs_pools")
	if err != nil {
		return err
	}
	const gib = 1024 * 1024 * 1024
	for name, pool := range pools {
		if pool == nil {
			continue
		}
		recordID := MakeStableHashId(sys.Id, name)
		record, err := app.FindRecordById(collection, recordID)
		if err != nil {
			if !errors.Is(err, sql.ErrNoRows) {
				return err
			}
			record = core.NewRecord(collection)
			record.Set("id", recordID)
			record.Set("system", sys.Id)
			record.Set("name", name)
			record.Set("display_name", pool.DisplayName)
			record.Set("health", pool.Health)
			record.Set("raw", pool.Raw)
			record.Set("size", uint64(pool.Total*gib))
			record.Set("alloc", uint64(pool.Used*gib))
			record.Set("free", uint64(max(pool.Total-pool.Used, 0)*gib))
			if err := app.SaveNoValidate(record); err != nil {
				return fmt.Errorf("creating ZFS pool summary %q: %w", name, err)
			}
			continue
		}
		if record.GetString("system") != sys.Id {
			continue
		}
		if record.GetString("health") == pool.Health && record.GetBool("raw") == pool.Raw && record.GetString("display_name") == pool.DisplayName {
			continue
		}
		record.Set("display_name", pool.DisplayName)
		record.Set("health", pool.Health)
		record.Set("raw", pool.Raw)
		record.Set("size", uint64(pool.Total*gib))
		record.Set("alloc", uint64(pool.Used*gib))
		record.Set("free", uint64(max(pool.Total-pool.Used, 0)*gib))
		if err := app.SaveNoValidate(record); err != nil {
			return fmt.Errorf("updating ZFS pool health %q: %w", name, err)
		}
	}
	return nil
}
