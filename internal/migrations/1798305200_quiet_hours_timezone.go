package migrations

import (
	"ganigeorgiev.com/pocketbase/pocketbase/core"
	m "ganigeorgiev.com/pocketbase/pocketbase/migrations"
)

func init() {
	m.Register(func(app core.App) error {
		collection, err := app.FindCollectionByNameOrId("quiet_hours")
		if err != nil {
			return err
		}
		if collection.Fields.GetByName("timezone") != nil {
			return nil
		}
		collection.Fields.Add(&core.TextField{Id: "quiet_hours_timezone", Name: "timezone", Max: 64})
		return app.Save(collection)
	}, func(app core.App) error {
		collection, err := app.FindCollectionByNameOrId("quiet_hours")
		if err != nil {
			return err
		}
		if field := collection.Fields.GetByName("timezone"); field == nil || field.GetId() != "quiet_hours_timezone" {
			return nil
		}
		collection.Fields.RemoveByName("timezone")
		return app.Save(collection)
	})
}
