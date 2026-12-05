package migrations

import (
	"ganigeorgiev.com/pocketbase/pocketbase/core"
	m "ganigeorgiev.com/pocketbase/pocketbase/migrations"
)

// Creates the Proxmox VE collections:
//   - pve_stats: per-system time series of running guest stats, rolled up like container_stats
//   - pve_guests: latest snapshot of every guest on each system's node
//
// Access rules are applied at startup by setCollectionAuthSettings.
func init() {
	m.Register(func(app core.App) error {
		systems, err := app.FindCollectionByNameOrId("systems")
		if err != nil {
			return err
		}

		systemRelation := func() *core.RelationField {
			return &core.RelationField{
				Name:          "system",
				CollectionId:  systems.Id,
				MaxSelect:     1,
				CascadeDelete: true,
				Required:      true,
			}
		}

		stats := core.NewBaseCollection("pve_stats")
		stats.Fields.Add(
			systemRelation(),
			&core.JSONField{Name: "stats", MaxSize: 2_000_000, Required: true},
			&core.SelectField{Name: "type", MaxSelect: 1, Required: true, Values: []string{"1m", "10m", "20m", "120m", "480m"}},
			&core.AutodateField{Name: "created", OnCreate: true},
			&core.AutodateField{Name: "updated", OnCreate: true, OnUpdate: true},
		)
		stats.AddIndex("idx_pve_stats_system_type_created", false, "`system`, `type`, `created`", "")
		if err := app.Save(stats); err != nil {
			return err
		}

		guests := core.NewBaseCollection("pve_guests")
		// ids are stable hashes of system id and vmid, written with raw SQL upserts
		if id, ok := guests.Fields.GetByName("id").(*core.TextField); ok {
			id.Min = 1
			id.Max = 15
		}
		guests.Fields.Add(
			systemRelation(),
			&core.NumberField{Name: "vmid", OnlyInt: true, Required: true},
			&core.TextField{Name: "name"},
			&core.TextField{Name: "type"},   // "qemu" or "lxc"
			&core.TextField{Name: "status"}, // "running", "stopped", ...
			&core.NumberField{Name: "cpu"},  // percent of host CPU
			&core.NumberField{Name: "maxcpu"},
			&core.NumberField{Name: "mem", OnlyInt: true}, // bytes
			&core.NumberField{Name: "maxmem", OnlyInt: true},
			&core.NumberField{Name: "disk", OnlyInt: true},
			&core.NumberField{Name: "maxdisk", OnlyInt: true},
			&core.NumberField{Name: "netSent", OnlyInt: true}, // bytes per second
			&core.NumberField{Name: "netRecv", OnlyInt: true},
			&core.NumberField{Name: "diskRead", OnlyInt: true},
			&core.NumberField{Name: "diskWrite", OnlyInt: true},
			&core.NumberField{Name: "uptime", OnlyInt: true}, // seconds
			&core.TextField{Name: "tags"},
			&core.TextField{Name: "hastate"},
			&core.NumberField{Name: "updated", OnlyInt: true, Required: true}, // unix ms
		)
		guests.AddIndex("idx_pve_guests_system", false, "`system`", "")
		guests.AddIndex("idx_pve_guests_updated", false, "`updated`", "")
		return app.Save(guests)
	}, func(app core.App) error {
		for _, name := range []string{"pve_guests", "pve_stats"} {
			collection, err := app.FindCollectionByNameOrId(name)
			if err != nil {
				continue
			}
			if err := app.Delete(collection); err != nil {
				return err
			}
		}
		return nil
	})
}
