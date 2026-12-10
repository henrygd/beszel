package migrations

import (
	"ganigeorgiev.com/pocketbase/pocketbase/core"
	m "ganigeorgiev.com/pocketbase/pocketbase/migrations"
)

// Creates adguard_stats, a per-system time series of AdGuard Home samples.
// Access rules are applied at startup by setCollectionAuthSettings.
func init() {
	m.Register(func(app core.App) error {
		systems, err := app.FindCollectionByNameOrId("systems")
		if err != nil {
			return err
		}
		stats := core.NewBaseCollection("adguard_stats")
		stats.Fields.Add(
			&core.RelationField{
				Name:          "system",
				CollectionId:  systems.Id,
				MaxSelect:     1,
				CascadeDelete: true,
				Required:      true,
			},
			&core.JSONField{Name: "stats", MaxSize: 200_000, Required: true},
			&core.SelectField{Name: "type", MaxSelect: 1, Required: true, Values: []string{"1m", "10m", "20m", "120m", "480m"}},
			&core.AutodateField{Name: "created", OnCreate: true},
			&core.AutodateField{Name: "updated", OnCreate: true, OnUpdate: true},
		)
		stats.AddIndex("idx_adguard_stats_system_type_created", false, "`system`, `type`, `created`", "")
		return app.Save(stats)
	}, func(app core.App) error {
		collection, err := app.FindCollectionByNameOrId("adguard_stats")
		if err != nil {
			return nil
		}
		return app.Delete(collection)
	})
}
