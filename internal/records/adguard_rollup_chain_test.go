//go:build testing

package records_test

import (
	"encoding/json"
	"testing"
	"time"

	"ganigeorgiev.com/pocketbase/dbx"
	"ganigeorgiev.com/pocketbase/pocketbase/core"
	"ganigeorgiev.com/pocketbase/pocketbase/tools/types"
	"github.com/henrygd/beszel/internal/entities/adguard"
	"github.com/henrygd/beszel/internal/records"
	"github.com/henrygd/beszel/internal/tests"
	"github.com/stretchr/testify/require"
)

// TestAdguardRollupChain walks the cron path from 1m samples through 10m, 20m,
// 120m and 480m. Each longer record is produced by CreateLongerRecords.
func TestAdguardRollupChain(t *testing.T) {
	hub, err := tests.NewTestHub(t.TempDir())
	require.NoError(t, err)
	defer hub.Cleanup()

	user, err := tests.CreateUser(hub, "adguard-rollup@example.com", "testtesttest")
	require.NoError(t, err)
	sys, err := tests.CreateRecord(hub, "systems", map[string]any{
		"name": "adguard", "host": "localhost", "port": "45876",
		"status": "up", "users": []string{user.Id},
	})
	require.NoError(t, err)

	now := time.Now().UTC()
	setCreated := func(rec *core.Record, when time.Time) {
		t.Helper()
		rec.SetRaw("created", when.Format(types.DefaultDateLayout))
		require.NoError(t, hub.SaveNoValidate(rec))
	}
	ofType := func(typ string) []*core.Record {
		t.Helper()
		rows, err := hub.FindAllRecords("adguard_stats", dbx.HashExp{"system": sys.Id, "type": typ})
		require.NoError(t, err)
		return rows
	}
	moveAll := func(typ string, when time.Time) {
		t.Helper()
		for _, rec := range ofType(typ) {
			setCreated(rec, when)
		}
	}
	moveNewest := func(typ string, when time.Time) {
		t.Helper()
		var newest *core.Record
		var newestAt time.Time
		for _, rec := range ofType(typ) {
			created := rec.GetDateTime("created").Time()
			if newest == nil || created.After(newestAt) {
				newest = rec
				newestAt = created
			}
		}
		require.NotNil(t, newest)
		setCreated(newest, when)
	}
	decode := func(rec *core.Record) adguard.Sample {
		t.Helper()
		var sample adguard.Sample
		require.NoError(t, json.Unmarshal([]byte(rec.GetString("stats")), &sample))
		return sample
	}
	seedMinutes := func(hostname string) {
		t.Helper()
		for i := range 9 {
			host := "dns"
			if hostname != "" && i == 8 {
				host = hostname
			}
			body, err := json.Marshal(adguard.Sample{
				Queries: 1, BlockedFiltering: 1, UpstreamMs: 10, UpstreamCount: 1,
				ProtectionEnabled: false, OffMinutes: 1,
				Clients:        []adguard.Client{{IP: "10.0.0.2", Hostname: host, Queries: 1}},
				Domains:        []adguard.NameCount{{Name: "ex.com", Count: 1}},
				BlockedDomains: []adguard.NameCount{{Name: "ads.example", Count: 1}},
			})
			require.NoError(t, err)
			rec, err := tests.CreateRecord(hub, "adguard_stats", map[string]any{
				"system": sys.Id, "type": "1m", "stats": string(body),
			})
			require.NoError(t, err)
			setCreated(rec, now.Add(-time.Duration(8-i)*time.Minute-15*time.Second))
		}
		records.NewRecordManager(hub).CreateLongerRecords()
	}
	// One 20m record is two 10m records, and each 10m record is nine 1m samples.
	// Older inputs are moved outside the next window so they are not summed twice.
	pair := func(hostname string, slot time.Duration) {
		t.Helper()
		seedMinutes("")
		moveAll("1m", now.Add(-30*time.Minute))
		moveNewest("10m", now.Add(-14*time.Minute))
		seedMinutes(hostname)
		moveAll("1m", now.Add(-30*time.Minute))
		moveAll("10m", now.Add(-16*time.Minute))
		if slot != 0 {
			moveNewest("20m", now.Add(slot))
		}
	}

	seedMinutes("")
	require.Len(t, ofType("10m"), 1)
	first := decode(ofType("10m")[0])
	require.Equal(t, uint64(9), first.Queries)
	require.Equal(t, uint16(9), first.OffMinutes)
	require.False(t, first.ProtectionEnabled)
	require.InDelta(t, 10.0, first.UpstreamMs/float64(first.UpstreamCount), 0.001)
	moveAll("1m", now.Add(-30*time.Minute))
	moveNewest("10m", now.Add(-14*time.Minute))
	seedMinutes("")
	moveAll("1m", now.Add(-30*time.Minute))
	moveAll("10m", now.Add(-16*time.Minute))
	require.Len(t, ofType("20m"), 1)
	require.Equal(t, uint64(18), decode(ofType("20m")[0]).Queries)
	moveNewest("20m", now.Add(-110*time.Minute))

	groupSlots := []time.Duration{
		-110 * time.Minute, -90 * time.Minute, -70 * time.Minute,
		-50 * time.Minute, -30 * time.Minute, 0,
	}
	hourSlots := []time.Duration{-400 * time.Minute, -300 * time.Minute, -200 * time.Minute, 0}
	for g, hourSlot := range hourSlots {
		slots := groupSlots
		if g == 0 {
			// The first 20m record of this group is already stored at -110m.
			slots = groupSlots[1:]
		}
		for i, slot := range slots {
			host := ""
			if g == len(hourSlots)-1 && i == len(slots)-1 {
				host = "renamed"
			}
			pair(host, slot)
		}
		if g == 0 {
			require.Len(t, ofType("120m"), 1)
			require.Equal(t, uint64(108), decode(ofType("120m")[0]).Queries)
		}
		if hourSlot != 0 {
			moveNewest("120m", now.Add(hourSlot))
		}
		moveAll("20m", now.Add(-200*time.Minute))
	}

	rolled := ofType("480m")
	require.Len(t, rolled, 1)
	got := decode(rolled[0])
	const want = uint64(4 * 6 * 2 * 9)
	require.Equal(t, want, got.Queries)
	require.Equal(t, want, got.BlockedFiltering)
	require.Equal(t, uint16(want), got.OffMinutes)
	require.False(t, got.ProtectionEnabled)
	require.Equal(t, want, got.UpstreamCount)
	require.InDelta(t, 10.0, got.UpstreamMs/float64(got.UpstreamCount), 0.001)
	require.Len(t, got.Clients, 1)
	require.Equal(t, "10.0.0.2", got.Clients[0].IP)
	require.Equal(t, "renamed", got.Clients[0].Hostname)
	require.Equal(t, want, got.Clients[0].Queries)
	require.Equal(t, []adguard.NameCount{{Name: "ex.com", Count: want}}, got.Domains)
	require.Equal(t, []adguard.NameCount{{Name: "ads.example", Count: want}}, got.BlockedDomains)
}
