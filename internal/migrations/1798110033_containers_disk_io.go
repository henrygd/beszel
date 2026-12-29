package migrations

import (
	"ganigeorgiev.com/pocketbase/pocketbase/core"
	m "ganigeorgiev.com/pocketbase/pocketbase/migrations"
)

func init() {
	m.Register(func(app core.App) error {
		collection, err := app.FindCollectionByNameOrId("containers")
		if err != nil {
			return err
		}
		collection.Fields.Add(
			&core.BoolField{Id: "containers_disk_io", Name: "diskIo"},       // false if the agent doesn't report disk I/O
			&core.NumberField{Id: "containers_disk_read", Name: "diskRead"}, // bytes per second
			&core.NumberField{Id: "containers_disk_write", Name: "diskWrite"},
		)
		return app.Save(collection)
	}, func(app core.App) error {
		collection, err := app.FindCollectionByNameOrId("containers")
		if err != nil {
			return err
		}
		for _, name := range []string{"diskIo", "diskRead", "diskWrite"} {
			collection.Fields.RemoveByName(name)
		}
		return app.Save(collection)
	})
}
