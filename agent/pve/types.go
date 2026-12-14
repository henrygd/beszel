package pve

import (
	"bytes"
	"math"
	"strconv"
)

// Resource is an entry from /cluster/resources. Only fields used by the agent
// are decoded. Counters (netin, netout, diskread, diskwrite) are cumulative bytes
// since the guest started.
type Resource struct {
	ID        string    `json:"id"`     // e.g. "qemu/100", "lxc/101", "node/pve"
	Type      string    `json:"type"`   // "qemu", "lxc", "node", "storage", ...
	Node      string    `json:"node"`   // node the resource lives on
	Status    string    `json:"status"` // guests: "running", "stopped", ...
	Name      string    `json:"name"`
	VMID      FlexUint  `json:"vmid"`
	Template  FlexUint  `json:"template"`
	CPU       FlexFloat `json:"cpu"`    // fraction (0-1) of maxcpu
	MaxCPU    FlexFloat `json:"maxcpu"` // guest vCPUs, or node CPU threads
	Mem       FlexUint  `json:"mem"`
	MaxMem    FlexUint  `json:"maxmem"`
	Disk      FlexUint  `json:"disk"`
	MaxDisk   FlexUint  `json:"maxdisk"`
	NetIn     FlexUint  `json:"netin"`
	NetOut    FlexUint  `json:"netout"`
	DiskRead  FlexUint  `json:"diskread"`
	DiskWrite FlexUint  `json:"diskwrite"`
	Uptime    FlexUint  `json:"uptime"`
	Tags      string    `json:"tags"`
	HAState   string    `json:"hastate"`
}

// IsGuest reports whether the resource is a VM or container.
func (r *Resource) IsGuest() bool {
	return r.Type == "qemu" || r.Type == "lxc"
}

type clusterStatusEntry struct {
	Type  string   `json:"type"`
	Name  string   `json:"name"`
	Local FlexUint `json:"local"`
}

// FlexFloat decodes a JSON number or numeric string. Older Proxmox versions
// encode some numeric fields as strings. Null, empty, and malformed values decode
// as zero so one odd field can't break the whole response.
type FlexFloat float64

func (f *FlexFloat) UnmarshalJSON(b []byte) error {
	*f = FlexFloat(parseFlexNumber(b))
	return nil
}

// FlexUint decodes a non-negative JSON number or numeric string like FlexFloat.
// Negative values decode as zero.
type FlexUint uint64

func (u *FlexUint) UnmarshalJSON(b []byte) error {
	if n, err := strconv.ParseUint(string(bytes.Trim(b, `"`)), 10, 64); err == nil {
		*u = FlexUint(n)
		return nil
	}
	v := parseFlexNumber(b)
	if v <= 0 {
		*u = 0
	} else if v >= math.MaxUint64 {
		*u = FlexUint(uint64(math.MaxUint64))
	} else {
		*u = FlexUint(v)
	}
	return nil
}

func parseFlexNumber(b []byte) float64 {
	b = bytes.Trim(bytes.TrimSpace(b), `"`)
	v, err := strconv.ParseFloat(string(b), 64)
	if err != nil || math.IsNaN(v) || math.IsInf(v, 0) {
		return 0
	}
	return v
}
