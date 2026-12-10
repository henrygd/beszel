//go:build testing

package systems_test

import (
	"encoding/json"
	"testing"

	"ganigeorgiev.com/pocketbase/dbx"
	"github.com/fxamacker/cbor/v2"
	"github.com/henrygd/beszel/internal/entities/proxmox"
	"github.com/henrygd/beszel/internal/entities/system"
	"github.com/henrygd/beszel/internal/hub/systems"
	"github.com/henrygd/beszel/internal/tests"
	"github.com/stretchr/testify/assert"
	"github.com/stretchr/testify/require"
)

type pveGuestRow struct {
	Id       string  `db:"id"`
	System   string  `db:"system"`
	VMID     int     `db:"vmid"`
	Name     string  `db:"name"`
	Type     string  `db:"type"`
	Status   string  `db:"status"`
	Cpu      float64 `db:"cpu"`
	Mem      int64   `db:"mem"`
	MaxMem   int64   `db:"maxmem"`
	NetSent  int64   `db:"netSent"`
	DiskRead int64   `db:"diskRead"`
	Tags     string  `db:"tags"`
}

func pveGuestRows(t *testing.T, hub *tests.TestHub, systemId string) []pveGuestRow {
	t.Helper()
	var rows []pveGuestRow
	require.NoError(t, hub.DB().Select("id", "system", "vmid", "name", "type", "status", "cpu", "mem", "maxmem", "netSent", "diskRead", "tags").
		From("pve_guests").Where(dbx.HashExp{"system": systemId}).OrderBy("vmid").All(&rows))
	return rows
}

func pveStatsRecords(t *testing.T, hub *tests.TestHub, systemId string) [][]proxmox.GuestStats {
	t.Helper()
	var rows []struct {
		Stats string `db:"stats"`
	}
	require.NoError(t, hub.DB().Select("stats").From("pve_stats").Where(dbx.HashExp{"system": systemId}).OrderBy("created").All(&rows))
	result := make([][]proxmox.GuestStats, 0, len(rows))
	for _, row := range rows {
		var stats []proxmox.GuestStats
		require.NoError(t, json.Unmarshal([]byte(row.Stats), &stats))
		result = append(result, stats)
	}
	return result
}

// roundTrip encodes data with CBOR and decodes it, as it travels from the agent.
func roundTrip(t *testing.T, data *system.CombinedData) *system.CombinedData {
	t.Helper()
	encoded, err := cbor.Marshal(data)
	require.NoError(t, err)
	var decoded system.CombinedData
	require.NoError(t, cbor.Unmarshal(encoded, &decoded))
	return &decoded
}

func TestCreateRecordsProxmox(t *testing.T) {
	hub, user := tests.GetHubWithUser(t)
	defer hub.Cleanup()
	records, err := tests.CreateSystems(hub, 2, user.Id, "paused")
	require.NoError(t, err)
	systemId := records[0].Id
	sys, err := hub.GetSystemManager().GetSystem(systemId)
	require.NoError(t, err)

	guests := []*proxmox.Guest{
		{VMID: 100, Name: "web", Type: proxmox.TypeQemu, Status: "running", Cpu: 12.5, MaxCpu: 4, Mem: 2 << 20, MaxMem: 4 << 30, NetIO: [2]uint64{1000, 2000}, DiskIO: [2]uint64{3000, 4000}, Uptime: 60, Tags: "a;b"},
		{VMID: 101, Name: "db", Type: proxmox.TypeLxc, Status: "stopped", MaxMem: 1 << 30},
		{VMID: 102, Name: "cache", Type: proxmox.TypeLxc, Status: "running", Cpu: 1, Mem: 1 << 20},
	}
	data := roundTrip(t, &system.CombinedData{
		Info:    system.Info{Proxmox: []uint16{3, 2}},
		Proxmox: guests,
	})
	require.Len(t, data.Proxmox, 3, "guests survive CBOR")
	assert.Equal(t, *guests[0], *data.Proxmox[0])

	_, err = sys.CreateRecords(data)
	require.NoError(t, err)

	rows := pveGuestRows(t, hub, systemId)
	require.Len(t, rows, 3, "stopped guests are stored")
	assert.Equal(t, systems.ProxmoxGuestId(systemId, 100), rows[0].Id)
	assert.Equal(t, "web", rows[0].Name)
	assert.Equal(t, "qemu", rows[0].Type)
	assert.Equal(t, 12.5, rows[0].Cpu)
	assert.Equal(t, int64(2<<20), rows[0].Mem)
	assert.Equal(t, int64(4<<30), rows[0].MaxMem)
	assert.Equal(t, int64(1000), rows[0].NetSent)
	assert.Equal(t, int64(3000), rows[0].DiskRead)
	assert.Equal(t, "a;b", rows[0].Tags)
	assert.Equal(t, "stopped", rows[1].Status)

	stats := pveStatsRecords(t, hub, systemId)
	require.Len(t, stats, 1)
	require.Len(t, stats[0], 2, "only running guests in pve_stats")
	assert.Equal(t, proxmox.GuestStats{VMID: 100, Name: "web", Cpu: 12.5, Mem: 2, NetIO: [2]uint64{1000, 2000}, DiskIO: [2]uint64{3000, 4000}}, stats[0][0])
	assert.Equal(t, uint32(102), stats[0][1].VMID)

	systemRecord, err := hub.FindRecordById("systems", systemId)
	require.NoError(t, err)
	var info struct {
		Proxmox []uint16 `json:"pve"`
	}
	require.NoError(t, systemRecord.UnmarshalJSONField("info", &info))
	assert.Equal(t, []uint16{3, 2}, info.Proxmox)

	t.Run("removed guests are pruned", func(t *testing.T) {
		_, err := sys.CreateRecords(roundTrip(t, &system.CombinedData{
			Info:    system.Info{Proxmox: []uint16{1, 1}},
			Proxmox: []*proxmox.Guest{{VMID: 100, Name: "web-renamed", Type: proxmox.TypeQemu, Status: "running"}},
		}))
		require.NoError(t, err)
		rows := pveGuestRows(t, hub, systemId)
		require.Len(t, rows, 1)
		assert.Equal(t, "web-renamed", rows[0].Name)
	})

	t.Run("failed poll keeps guests", func(t *testing.T) {
		_, err := sys.CreateRecords(roundTrip(t, &system.CombinedData{Info: system.Info{ProxmoxConfigured: true}}))
		require.NoError(t, err)
		assert.Len(t, pveGuestRows(t, hub, systemId), 1)
		assert.Len(t, pveStatsRecords(t, hub, systemId), 2, "no pve_stats record without data")

		systemRecord, err := hub.FindRecordById("systems", systemId)
		require.NoError(t, err)
		var info map[string]any
		require.NoError(t, systemRecord.UnmarshalJSONField("info", &info))
		assert.Equal(t, true, info["pvc"], "the UI still shows Proxmox")
		assert.NotContains(t, info, "pve")
	})

	t.Run("empty poll clears guests", func(t *testing.T) {
		data := roundTrip(t, &system.CombinedData{Info: system.Info{Proxmox: []uint16{0, 0}}})
		require.NotNil(t, data.Info.Proxmox, "[0, 0] survives CBOR")
		_, err := sys.CreateRecords(data)
		require.NoError(t, err)
		assert.Empty(t, pveGuestRows(t, hub, systemId))
		assert.Len(t, pveStatsRecords(t, hub, systemId), 2, "no pve_stats record without running guests")
	})

	t.Run("null guests are dropped", func(t *testing.T) {
		data := &system.CombinedData{
			Info:    system.Info{Proxmox: []uint16{1, 1}},
			Proxmox: []*proxmox.Guest{nil, {VMID: 200, Name: "x", Type: proxmox.TypeLxc, Status: "running"}},
		}
		_, err := sys.CreateRecords(roundTrip(t, data))
		require.NoError(t, err)
		assert.Len(t, pveGuestRows(t, hub, systemId), 1)
	})

	t.Run("same vmid on another system is a separate row", func(t *testing.T) {
		otherId := records[1].Id
		other, err := hub.GetSystemManager().GetSystem(otherId)
		require.NoError(t, err)
		_, err = other.CreateRecords(roundTrip(t, &system.CombinedData{
			Info:    system.Info{Proxmox: []uint16{1, 1}},
			Proxmox: []*proxmox.Guest{{VMID: 200, Name: "migrated", Type: proxmox.TypeLxc, Status: "running"}},
		}))
		require.NoError(t, err)
		otherRows := pveGuestRows(t, hub, otherId)
		require.Len(t, otherRows, 1)
		assert.NotEqual(t, systems.ProxmoxGuestId(systemId, 200), otherRows[0].Id)
		rows := pveGuestRows(t, hub, systemId)
		require.Len(t, rows, 1)
		assert.Equal(t, "x", rows[0].Name)
	})

	t.Run("id collision with another system", func(t *testing.T) {
		otherId := records[1].Id
		_, err := hub.DB().Insert("pve_guests", dbx.Params{
			"id": systems.ProxmoxGuestId(systemId, 300), "system": otherId, "vmid": 999, "name": "other", "updated": 1,
		}).Execute()
		require.NoError(t, err)

		_, err = sys.CreateRecords(roundTrip(t, &system.CombinedData{
			Info: system.Info{Proxmox: []uint16{2, 2}},
			Proxmox: []*proxmox.Guest{
				{VMID: 300, Name: "collides", Type: proxmox.TypeQemu, Status: "running"},
				{VMID: 301, Name: "saved", Type: proxmox.TypeQemu, Status: "running"},
			},
		}))
		require.NoError(t, err, "a collision doesn't fail the update")

		rows := pveGuestRows(t, hub, systemId)
		require.Len(t, rows, 1)
		assert.Equal(t, "saved", rows[0].Name)
		var name string
		require.NoError(t, hub.DB().Select("name").From("pve_guests").
			Where(dbx.HashExp{"id": systems.ProxmoxGuestId(systemId, 300), "system": otherId}).Row(&name))
		assert.Equal(t, "other", name, "the other system's guest is unchanged")
	})
}
