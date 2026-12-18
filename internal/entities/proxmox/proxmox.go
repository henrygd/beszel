// Package proxmox defines the Proxmox VE guest data exchanged between the agent and hub.
package proxmox

import (
	"encoding/json"
	"math"
)

// Guest types reported by Proxmox VE.
const (
	TypeQemu = "qemu"
	TypeLxc  = "lxc"
)

// StatusRunning is the Proxmox VE status of a running guest. Other values include
// "stopped", "paused", "suspended", and "unknown".
const StatusRunning = "running"

// Guest is a Proxmox VE virtual machine or LXC container on the agent's node, as
// sent from the agent to the hub.
type Guest struct {
	VMID    uint32    `cbor:"0,keyasint"`
	Name    string    `cbor:"1,keyasint"`
	Type    string    `cbor:"2,keyasint"`            // "qemu" or "lxc"
	Status  string    `cbor:"3,keyasint"`            // "running", "stopped", ...
	Cpu     float64   `cbor:"4,keyasint,omitzero"`   // percent of host CPU
	MaxCpu  float64   `cbor:"5,keyasint,omitzero"`   // vCPUs (can be fractional for LXC cpulimit)
	Mem     uint64    `cbor:"6,keyasint,omitzero"`   // bytes
	MaxMem  uint64    `cbor:"7,keyasint,omitzero"`   // bytes
	Disk    uint64    `cbor:"8,keyasint,omitzero"`   // bytes used (always 0 for qemu)
	MaxDisk uint64    `cbor:"9,keyasint,omitzero"`   // bytes (qemu: all disks; lxc: root disk)
	NetIO   [2]uint64 `cbor:"10,keyasint,omitzero"`  // [sent, recv] bytes per second
	DiskIO  [2]uint64 `cbor:"11,keyasint,omitzero"`  // [read, write] bytes per second
	Uptime  uint64    `cbor:"12,keyasint,omitzero"`  // seconds
	Tags    string    `cbor:"13,keyasint,omitempty"` // semicolon separated
	HAState string    `cbor:"14,keyasint,omitempty"` // HA manager state, if managed
}

// Running reports whether the guest is running.
func (g *Guest) Running() bool {
	return g.Status == StatusRunning
}

// GuestStats is the compact per-guest sample stored in pve_stats records and sent
// in realtime updates for charts.
type GuestStats struct {
	VMID   uint32    `json:"i"`
	Name   string    `json:"n"`
	Cpu    float64   `json:"c"`
	Mem    float64   `json:"m"`          // MB
	NetIO  [2]uint64 `json:"b,omitzero"` // [sent, recv] bytes per second
	DiskIO [2]uint64 `json:"d,omitzero"` // [read, write] bytes per second
}

// RunningStats returns chart samples for the running guests in guests.
func RunningStats(guests []*Guest) []GuestStats {
	stats := make([]GuestStats, 0, len(guests))
	for _, g := range guests {
		if g == nil || !g.Running() {
			continue
		}
		stats = append(stats, GuestStats{
			VMID:   g.VMID,
			Name:   g.Name,
			Cpu:    g.Cpu,
			Mem:    bytesToMegabytes(g.Mem),
			NetIO:  g.NetIO,
			DiskIO: g.DiskIO,
		})
	}
	return stats
}

func bytesToMegabytes(b uint64) float64 {
	return math.Round(float64(b)/1048576*100) / 100
}

// GuestDetails holds the Proxmox VE API responses for one guest.
type GuestDetails struct {
	Type   string          `json:"type" cbor:"0,keyasint"`
	Status json.RawMessage `json:"status" cbor:"1,keyasint"` // /nodes/{node}/{type}/{vmid}/status/current
	Config json.RawMessage `json:"config" cbor:"2,keyasint"` // /nodes/{node}/{type}/{vmid}/config, redacted by the agent
	// ConfigError is why Config is missing, if the token isn't allowed to read it.
	ConfigError string `json:"configError,omitempty" cbor:"3,keyasint,omitempty"`
}
