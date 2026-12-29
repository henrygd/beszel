package migrations

import (
	"math"

	"ganigeorgiev.com/pocketbase/dbx"
	"ganigeorgiev.com/pocketbase/pocketbase/core"
	m "ganigeorgiev.com/pocketbase/pocketbase/migrations"
)

// Bandwidth thresholds are stored in MB/s. The GB/s option used to store multiples of
// 1024 and now stores multiples of 1000, so 2 GB/s changes from 2048 to 2000.
func init() {
	m.Register(func(app core.App) error {
		return rescaleBandwidthAlerts(app, 1024, 1000, 0)
	}, func(app core.App) error {
		// values up to 250 are shown in MB/s, so leave them alone
		return rescaleBandwidthAlerts(app, 1000, 1024, 250)
	})
}

// rescaleBandwidthAlerts converts thresholds above minValue that were shown in GB/s,
// which are those from 0.1 to 5 GB/s in steps of 0.1.
func rescaleBandwidthAlerts(app core.App, from, to, minValue float64) error {
	var alerts []struct {
		Id    string  `db:"id"`
		Value float64 `db:"value"`
	}
	err := app.DB().Select("id", "value").From("alerts").
		Where(dbx.HashExp{"name": "Bandwidth"}).All(&alerts)
	if err != nil {
		return err
	}
	for _, alert := range alerts {
		tenths := alert.Value / from * 10
		rounded := math.Round(tenths)
		if alert.Value <= minValue || rounded < 1 || rounded > 50 || math.Abs(tenths-rounded) > 1e-5 {
			continue
		}
		// update the column directly to skip record hooks
		_, err := app.DB().Update("alerts", dbx.Params{"value": rounded * to / 10}, dbx.HashExp{"id": alert.Id}).Execute()
		if err != nil {
			return err
		}
	}
	return nil
}
