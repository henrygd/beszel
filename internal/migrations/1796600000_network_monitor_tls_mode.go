package migrations

import (
	"ganigeorgiev.com/pocketbase/pocketbase/core"
	m "ganigeorgiev.com/pocketbase/pocketbase/migrations"
)

func init() {
	m.Register(func(app core.App) error {
		collection, err := app.FindCollectionByNameOrId("network_monitors")
		if err != nil {
			return err
		}
		// TLS negotiated by TCP monitors after connecting; empty means plain TCP.
		collection.Fields.Add(&core.SelectField{
			Id:        "nm_tls_mode",
			Name:      "tlsMode",
			MaxSelect: 1,
			Values:    []string{"tls", "starttls"},
		})
		return app.Save(collection)
	}, func(app core.App) error {
		collection, err := app.FindCollectionByNameOrId("network_monitors")
		if err != nil {
			return err
		}
		collection.Fields.RemoveByName("tlsMode")
		return app.Save(collection)
	})
}
