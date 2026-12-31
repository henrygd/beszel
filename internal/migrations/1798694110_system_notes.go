package migrations

import (
	"ganigeorgiev.com/pocketbase/pocketbase/core"
	m "ganigeorgiev.com/pocketbase/pocketbase/migrations"
)

// Creates the system_notes collection: markdown notes that a user keeps about a system.
//
// Access rules are applied at startup by setCollectionAuthSettings.
func init() {
	m.Register(func(app core.App) error {
		systems, err := app.FindCollectionByNameOrId("systems")
		if err != nil {
			return err
		}
		users, err := app.FindCollectionByNameOrId("users")
		if err != nil {
			return err
		}

		notes := core.NewBaseCollection("system_notes")
		notes.Fields.Add(
			&core.RelationField{Name: "user", CollectionId: users.Id, MaxSelect: 1, CascadeDelete: true, Required: true},
			&core.RelationField{Name: "system", CollectionId: systems.Id, MaxSelect: 1, CascadeDelete: true, Required: true},
			&core.TextField{Name: "title", Max: 200, Required: true},
			&core.TextField{Name: "content", Max: 50_000},
			&core.AutodateField{Name: "created", OnCreate: true},
			&core.AutodateField{Name: "updated", OnCreate: true, OnUpdate: true},
		)
		notes.AddIndex("idx_system_notes_user_system", false, "`user`, `system`", "")
		return app.Save(notes)
	}, func(app core.App) error {
		notes, err := app.FindCollectionByNameOrId("system_notes")
		if err != nil {
			return nil
		}
		return app.Delete(notes)
	})
}
