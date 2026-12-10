package systems

import (
	"encoding/json"

	"github.com/henrygd/beszel/internal/entities/adguard"

	"ganigeorgiev.com/pocketbase/dbx"
	"ganigeorgiev.com/pocketbase/pocketbase/core"
)

// createAdguardRecord stores one AdGuard sample. The same sample id is not stored twice,
// so a retry after the hub already saved it does not double the totals.
func createAdguardRecord(app core.App, sample *adguard.Sample, systemId string) error {
	if sample == nil {
		return nil
	}
	collection, err := app.FindCachedCollectionByNameOrId("adguard_stats")
	if err != nil {
		return err
	}
	if sample.ID != "" {
		var last struct {
			Stats string `db:"stats"`
		}
		err := app.DB().NewQuery("SELECT stats FROM adguard_stats WHERE system = {:system} AND type = '1m' ORDER BY created DESC LIMIT 1").
			Bind(dbx.Params{"system": systemId}).One(&last)
		if err == nil {
			var prev adguard.Sample
			if json.Unmarshal([]byte(last.Stats), &prev) == nil && prev.ID == sample.ID {
				return nil
			}
		}
	}
	record := core.NewRecord(collection)
	record.Set("system", systemId)
	record.Set("stats", sample)
	record.Set("type", "1m")
	return app.SaveNoValidate(record)
}
