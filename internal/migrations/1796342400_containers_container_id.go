package migrations

import (
	"ganigeorgiev.com/pocketbase/pocketbase/core"
	m "ganigeorgiev.com/pocketbase/pocketbase/migrations"
)

// Container record IDs used to be the Docker container ID, which let one system
// claim another system's containers. Records now use an ID derived from the
// system and container IDs, with the Docker ID kept in containerId.
//
// Container records are short-lived and rewritten on every system update, so
// existing rows are cleared instead of converted.
func init() {
	m.Register(func(app core.App) error {
		collection, err := app.FindCollectionByNameOrId("containers")
		if err != nil {
			return err
		}
		if _, err := app.DB().NewQuery("DELETE FROM containers").Execute(); err != nil {
			return err
		}
		collection.Fields.Add(&core.TextField{
			Id:   "text_container_id",
			Name: "containerId",
			Max:  64,
		})
		return app.Save(collection)
	}, func(app core.App) error {
		collection, err := app.FindCollectionByNameOrId("containers")
		if err != nil {
			return err
		}
		if _, err := app.DB().NewQuery("DELETE FROM containers").Execute(); err != nil {
			return err
		}
		collection.Fields.RemoveByName("containerId")
		return app.Save(collection)
	})
}
