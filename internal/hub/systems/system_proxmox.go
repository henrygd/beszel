package systems

import (
	"context"
	"strconv"
	"time"

	"github.com/henrygd/beszel/internal/common"
	"github.com/henrygd/beszel/internal/entities/proxmox"

	"ganigeorgiev.com/pocketbase/dbx"
	"ganigeorgiev.com/pocketbase/pocketbase/core"
)

// ProxmoxGuestId returns the pve_guests record id for a guest on a system.
func ProxmoxGuestId(systemId string, vmid uint32) string {
	return MakeStableHashId(systemId, "pve", strconv.FormatUint(uint64(vmid), 10))
}

// createProxmoxRecords stores a successful Proxmox poll: it replaces the system's
// pve_guests snapshot and adds a pve_stats record for running guests.
func createProxmoxRecords(app core.App, guests []*proxmox.Guest, systemId string) error {
	if err := replaceProxmoxGuestRecords(app, guests, systemId); err != nil {
		return err
	}
	stats := proxmox.RunningStats(guests)
	if len(stats) == 0 {
		return nil
	}
	collection, err := app.FindCachedCollectionByNameOrId("pve_stats")
	if err != nil {
		return err
	}
	record := core.NewRecord(collection)
	record.Set("system", systemId)
	record.Set("stats", stats)
	record.Set("type", "1m")
	return app.SaveNoValidate(record)
}

// insertProxmoxGuestSQL skips ids already in use, so an id collision can't change
// another system's guest or fail the whole update.
const insertProxmoxGuestSQL = `
INSERT INTO pve_guests (
	id, system, vmid, name, type, status, cpu, maxcpu, mem, maxmem, disk, maxdisk,
	netSent, netRecv, diskRead, diskWrite, uptime, tags, hastate, updated
) VALUES (
	{:id}, {:system}, {:vmid}, {:name}, {:type}, {:status}, {:cpu}, {:maxcpu}, {:mem}, {:maxmem}, {:disk}, {:maxdisk},
	{:netSent}, {:netRecv}, {:diskRead}, {:diskWrite}, {:uptime}, {:tags}, {:hastate}, {:updated}
) ON CONFLICT(id) DO NOTHING`

// replaceProxmoxGuestRecords replaces the system's pve_guests rows with guests.
// It must run in a transaction so that readers never see a partial list.
func replaceProxmoxGuestRecords(app core.App, guests []*proxmox.Guest, systemId string) error {
	if _, err := app.DB().Delete("pve_guests", dbx.HashExp{"system": systemId}).Execute(); err != nil {
		return err
	}
	insert := app.DB().NewQuery(insertProxmoxGuestSQL).Prepare()
	defer insert.Close()
	updated := time.Now().UTC().UnixMilli()
	for _, g := range guests {
		if g == nil {
			continue
		}
		_, err := insert.Bind(dbx.Params{
			"id":        ProxmoxGuestId(systemId, g.VMID),
			"system":    systemId,
			"vmid":      g.VMID,
			"name":      g.Name,
			"type":      g.Type,
			"status":    g.Status,
			"cpu":       g.Cpu,
			"maxcpu":    g.MaxCpu,
			"mem":       g.Mem,
			"maxmem":    g.MaxMem,
			"disk":      g.Disk,
			"maxdisk":   g.MaxDisk,
			"netSent":   g.NetIO[0],
			"netRecv":   g.NetIO[1],
			"diskRead":  g.DiskIO[0],
			"diskWrite": g.DiskIO[1],
			"uptime":    g.Uptime,
			"tags":      g.Tags,
			"hastate":   g.HAState,
			"updated":   updated,
		}).Execute()
		if err != nil {
			return err
		}
	}
	return nil
}

// FetchProxmoxGuestDetails fetches live status and config for a guest from the agent.
func (sys *System) FetchProxmoxGuestDetails(vmid uint32) (proxmox.GuestDetails, error) {
	ctx, cancel := context.WithTimeout(context.Background(), 15*time.Second)
	defer cancel()
	var result proxmox.GuestDetails
	err := sys.request(ctx, common.GetProxmoxGuestDetails, common.ProxmoxGuestDetailsRequest{VMID: vmid}, &result)
	return result, err
}
