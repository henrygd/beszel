package migrations

import (
	"ganigeorgiev.com/pocketbase/pocketbase/core"
	m "ganigeorgiev.com/pocketbase/pocketbase/migrations"
)

// Adds a tags field to systems: a JSON array of tag names, normalized by the hub on save.
func init() {
	m.Register(func(app core.App) error {
		systems, err := app.FindCollectionByNameOrId("systems")
		if err != nil {
			return err
		}
		if systems.Fields.GetByName("tags") != nil {
			return nil
		}
		systems.Fields.Add(&core.JSONField{Name: "tags", MaxSize: 4_000})
		return app.Save(systems)
	}, func(app core.App) error {
		systems, err := app.FindCollectionByNameOrId("systems")
		if err != nil {
			return err
		}
		systems.Fields.RemoveByName("tags")
		return app.Save(systems)
	})
}
