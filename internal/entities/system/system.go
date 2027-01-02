package system

// TODO: this is confusing, make common package with common/types common/helpers etc

import (
	"encoding/json"
	"math"
	"time"

	"github.com/henrygd/beszel/internal/entities/container"
	"github.com/henrygd/beszel/internal/entities/monitor"
	"github.com/henrygd/beszel/internal/entities/proxmox"
	"github.com/henrygd/beszel/internal/entities/systemd"
)

// WiFi describes a currently connected station interface, or an access point
// when AP is set. Keys in WiFi maps are OS interface identities, not SSIDs.
// Signal is native dBm only; nil means the OS confirmed association but could
// not supply RSSI (never convert quality %). For an AP, Signal is the average
// RSSI of associated clients, and nil means no client reported one.
type WiFi struct {
	SSID   string   `json:"s,omitempty" cbor:"0,keyasint,omitempty"`
	Signal *float64 `json:"r,omitempty" cbor:"1,keyasint,omitempty"`
	AP     bool     `json:"a,omitzero" cbor:"2,keyasint,omitempty"`
	// Profile is the connection profile name (Windows only), set when it differs from the SSID
	Profile string `json:"p,omitempty" cbor:"3,keyasint,omitempty"`
}

type Stats struct {
	Cpu            float64             `json:"cpu" cbor:"0,keyasint"`
	MaxCpu         float64             `json:"cpum,omitzero" cbor:"-"`
	Mem            float64             `json:"m" cbor:"2,keyasint"`  // Deprecated: GB, use MemBytes. Memory GB fields are kept for older hubs and integrations.
	MaxMem         float64             `json:"mm,omitzero" cbor:"-"` // Deprecated: GB, use MaxMemBytes.
	MemUsed        float64             `json:"mu" cbor:"3,keyasint"` // Deprecated: GB, use MemBytes.
	MemPct         float64             `json:"mp" cbor:"4,keyasint"`
	MemBuffCache   float64             `json:"mb" cbor:"5,keyasint"`                    // Deprecated: GB, use MemBytes.
	MemZfsArc      float64             `json:"mz,omitzero" cbor:"6,keyasint,omitempty"` // Deprecated: GB, use MemBytes.
	Swap           float64             `json:"s,omitzero" cbor:"7,keyasint,omitempty"`  // Deprecated: GB, use SwapBytes.
	SwapUsed       float64             `json:"su,omitzero" cbor:"8,keyasint,omitempty"` // Deprecated: GB, use SwapBytes.
	DiskTotal      float64             `json:"d" cbor:"9,keyasint"`                     // Deprecated: GiB, use DiskBytes.
	DiskUsed       float64             `json:"du" cbor:"10,keyasint"`                   // Deprecated: GiB, use DiskBytes.
	DiskPct        float64             `json:"dp" cbor:"11,keyasint"`
	DiskReadPs     float64             `json:"dr,omitzero" cbor:"12,keyasint,omitzero"` // Deprecated: sent by agents < 0.13.0. Migrated to DiskIO by the hub.
	DiskWritePs    float64             `json:"dw,omitzero" cbor:"13,keyasint,omitzero"` // Deprecated: sent by agents < 0.13.0. Migrated to DiskIO by the hub.
	NetworkSent    float64             `json:"ns,omitzero" cbor:"16,keyasint,omitzero"`
	NetworkRecv    float64             `json:"nr,omitzero" cbor:"17,keyasint,omitzero"`
	MaxNetworkSent float64             `json:"nsm,omitzero" cbor:"-"`
	MaxNetworkRecv float64             `json:"nrm,omitzero" cbor:"-"`
	Temperatures   map[string]float64  `json:"t,omitempty" cbor:"20,keyasint,omitempty"`
	ExtraFs        map[string]*FsStats `json:"efs,omitempty" cbor:"21,keyasint,omitempty"`
	GPUData        map[string]GPUData  `json:"g,omitempty" cbor:"22,keyasint,omitempty"`
	// cbor keys 23-25 were LoadAvg1/5/15 (removed) - do not reuse
	Bandwidth         [2]uint64            `json:"b,omitzero" cbor:"26,keyasint,omitzero"` // [sent bytes, recv bytes]
	MaxBandwidth      [2]uint64            `json:"bm,omitzero" cbor:"-"`                   // [sent bytes, recv bytes]
	LoadAvg           [3]float64           `json:"la,omitempty" cbor:"28,keyasint"`
	Battery           Battery              `json:"bat,omitzero" cbor:"29,keyasint,omitzero"`    // [percent, charge state]
	NetworkInterfaces map[string][4]uint64 `json:"ni,omitempty" cbor:"31,keyasint,omitempty"`   // [upload bytes, download bytes, total upload, total download]
	DiskIO            [2]uint64            `json:"dio,omitzero" cbor:"32,keyasint,omitzero"`    // [read bytes, write bytes]
	MaxDiskIO         [2]uint64            `json:"diom,omitzero" cbor:"-"`                      // [max read bytes, max write bytes]
	CpuBreakdown      []float64            `json:"cpub,omitempty" cbor:"33,keyasint,omitempty"` // [user, system, iowait, steal, idle, irq, softirq, nice]
	CpuCoresUsage     Uint8Slice           `json:"cpus,omitempty" cbor:"34,keyasint,omitempty"` // per-core busy usage [CPU0..]
	DiskIoStats       [6]float64           `json:"dios,omitzero" cbor:"35,keyasint,omitzero"`   // [read time %, write time %, io utilization %, r_await ms, w_await ms, weighted io %]
	MaxDiskIoStats    [6]float64           `json:"diosm,omitzero" cbor:"-"`                     // max values for DiskIoStats
	Fans              map[string]uint16    `json:"f,omitempty" cbor:"36,keyasint,omitempty"`
	Batteries         map[string]uint8     `json:"bats,omitempty" cbor:"37,keyasint,omitempty"`
	ZfsPools          map[string]*ZfsPool  `json:"z,omitempty" cbor:"39,keyasint,omitempty"`  // ZFS pool metrics, keyed by pool name
	DiskIOTotal       [2]uint64            `json:"diot,omitzero" cbor:"38,keyasint,omitzero"` // [total read bytes, total write bytes] cumulative device counters
	WiFi              map[string]int8      `json:"wf,omitempty" cbor:"40,keyasint,omitempty"` // RSSI dBm keyed by interface; unavailable readings omitted
	MemBytes          [4]uint64            `json:"mem,omitzero" cbor:"41,keyasint,omitzero"`  // [total, used, buff/cache, zfs arc] bytes
	MaxMemBytes       uint64               `json:"memm,omitzero" cbor:"-"`                    // max used memory bytes
	SwapBytes         [2]uint64            `json:"swap,omitzero" cbor:"42,keyasint,omitzero"` // [total, used] bytes
	TcpConnections    [3]uint32            `json:"tcp,omitzero" cbor:"43,keyasint,omitzero"`  // [established (incl. close_wait), time_wait, total] TCP sockets (Linux only)
	// Per-interface event counts since the previous sample: [errors sent, errors recv, discards sent, discards recv]
	NetworkInterfaceErrors map[string][4]uint64 `json:"nie,omitempty" cbor:"44,keyasint,omitempty"`
	InodesTotal            float64              `json:"it,omitzero" cbor:"45,keyasint,omitzero"` // root filesystem inode total
	InodesUsed             float64              `json:"iu,omitzero" cbor:"46,keyasint,omitzero"` // root filesystem inode used
	// [swap in, swap out] bytes/sec. nil when the agent doesn't report it (older agent, other OS, missing kernel support); zero is a real reading.
	SwapIO    *[2]uint64 `json:"swio,omitempty" cbor:"47,keyasint,omitempty"`
	DiskBytes [2]uint64  `json:"disk,omitzero" cbor:"48,keyasint,omitzero"` // [total, used] bytes
}

// SwapUsedPct returns the percentage of swap in use, or nil if no swap is
// configured. Records from agents before 0.21.1 only have the deprecated GB fields.
func (s *Stats) SwapUsedPct() *float64 {
	total, used := float64(s.SwapBytes[0]), float64(s.SwapBytes[1])
	if total == 0 {
		total, used = s.Swap, s.SwapUsed
	}
	if total <= 0 {
		return nil
	}
	pct := math.Round(used/total*100*100) / 100
	return &pct
}

// ZfsPool holds per-pool ZFS metrics for a single collection interval.
type ZfsPool struct {
	DisplayName string  `json:"n,omitempty" cbor:"8,keyasint,omitempty"`
	HideUsage   bool    `json:"hu,omitzero" cbor:"6,keyasint,omitempty"` // equivalent filesystem usage chart exists
	HideIO      bool    `json:"hi,omitzero" cbor:"7,keyasint,omitempty"` // equivalent filesystem I/O chart exists
	Raw         bool    `json:"raw,omitzero" cbor:"5,keyasint,omitempty"`
	Total       float64 `json:"d" cbor:"0,keyasint"`                     // total capacity in GiB
	Used        float64 `json:"du" cbor:"1,keyasint"`                    // allocated in GiB
	ReadBytes   uint64  `json:"rb,omitzero" cbor:"2,keyasint,omitzero"`  // read throughput in bytes/s
	WriteBytes  uint64  `json:"wb,omitzero" cbor:"3,keyasint,omitzero"`  // write throughput in bytes/s
	Health      string  `json:"h,omitempty" cbor:"4,keyasint,omitempty"` // ONLINE, DEGRADED, FAULTED, ...
}

// Uint8Slice wraps []uint8 to customize JSON encoding while keeping CBOR efficient.
// JSON: encodes as array of numbers (avoids base64 string).
// CBOR: falls back to default handling for []uint8 (byte string), keeping payload small.
type Uint8Slice []uint8

func (s Uint8Slice) MarshalJSON() ([]byte, error) {
	if s == nil {
		return []byte("null"), nil
	}
	// Convert to wider ints to force array-of-numbers encoding.
	arr := make([]uint16, len(s))
	for i, v := range s {
		arr[i] = uint16(v)
	}
	return json.Marshal(arr)
}

// UnmarshalJSON accepts the numeric array written by MarshalJSON. Without it,
// encoding/json/v2 (used by PocketBase to read record JSON fields) only accepts
// base64 strings for byte slices and rejects the whole value.
func (s *Uint8Slice) UnmarshalJSON(data []byte) error {
	var arr []uint8
	if err := json.Unmarshal(data, &arr); err != nil {
		return err
	}
	*s = arr
	return nil
}

// Battery stores the representative battery's percent and charge state.
// Its custom JSON encoding keeps the public and persisted representation as a
// numeric tuple under both encoding/json v1 and v2.
type Battery [2]uint8

func (b Battery) MarshalJSON() ([]byte, error) {
	return json.Marshal([2]uint16{uint16(b[0]), uint16(b[1])})
}

func (b *Battery) UnmarshalJSON(data []byte) error {
	var arr [2]uint8
	if err := json.Unmarshal(data, &arr); err != nil {
		return err
	}
	*b = arr
	return nil
}

type GPUData struct {
	Name        string             `json:"n" cbor:"0,keyasint"`
	Temperature float64            `json:"-"`
	MemoryUsed  float64            `json:"mu,omitzero" cbor:"1,keyasint,omitempty,omitzero"`
	MemoryTotal float64            `json:"mt,omitzero" cbor:"2,keyasint,omitempty,omitzero"`
	Usage       float64            `json:"u" cbor:"3,keyasint,omitempty"`
	Power       float64            `json:"p,omitzero" cbor:"4,keyasint,omitempty"`
	Count       float64            `json:"-"`
	Engines     map[string]float64 `json:"e,omitempty" cbor:"5,keyasint,omitempty"`
	PowerPkg    float64            `json:"pp,omitzero" cbor:"6,keyasint,omitempty"`
}

type FsStats struct {
	Root              bool       `json:"-"`
	Mountpoint        string     `json:"-"`
	Name              string     `json:"-"`
	DiskTotal         float64    `json:"d" cbor:"0,keyasint"`                     // Deprecated: GiB, use DiskBytes.
	DiskUsed          float64    `json:"du" cbor:"1,keyasint"`                    // Deprecated: GiB, use DiskBytes.
	TotalRead         uint64     `json:"tr,omitzero" cbor:"9,keyasint,omitzero"`  // cumulative device read bytes
	TotalWrite        uint64     `json:"tw,omitzero" cbor:"10,keyasint,omitzero"` // cumulative device write bytes
	DiskReadPs        float64    `json:"r,omitzero" cbor:"2,keyasint,omitzero"`   // Deprecated: sent by agents < 0.13.0. Migrated to DiskReadBytes/DiskWriteBytes by the hub.
	DiskWritePs       float64    `json:"w,omitzero" cbor:"3,keyasint,omitzero"`   // Deprecated: sent by agents < 0.13.0. Migrated to DiskReadBytes/DiskWriteBytes by the hub.
	DiskReadBytes     uint64     `json:"rb" cbor:"6,keyasint,omitempty"`
	DiskWriteBytes    uint64     `json:"wb" cbor:"7,keyasint,omitempty"`
	MaxDiskReadBytes  uint64     `json:"rbm,omitzero" cbor:"-"`
	MaxDiskWriteBytes uint64     `json:"wbm,omitzero" cbor:"-"`
	DiskIoStats       [6]float64 `json:"dios,omitzero" cbor:"8,keyasint,omitzero"`  // [read time %, write time %, io utilization %, r_await ms, w_await ms, weighted io %]
	MaxDiskIoStats    [6]float64 `json:"diosm,omitzero" cbor:"-"`                   // max values for DiskIoStats
	InodesTotal       float64    `json:"it,omitzero" cbor:"11,keyasint,omitzero"`   // inode total
	InodesUsed        float64    `json:"iu,omitzero" cbor:"12,keyasint,omitzero"`   // inode used
	DiskBytes         [2]uint64  `json:"disk,omitzero" cbor:"13,keyasint,omitzero"` // [total, used] bytes
}

type NetIoStats struct {
	BytesRecv uint64
	BytesSent uint64
	Time      time.Time
	Name      string
}

type Os = uint8

const (
	Linux Os = iota
	Darwin
	Windows
	Freebsd
	OpenBSD
)

type ConnectionType = uint8

const (
	ConnectionTypeNone ConnectionType = iota
	ConnectionTypeSSH
	ConnectionTypeWebSocket
)

// Core system data that is needed in All Systems table
type Info struct {
	Hostname      string `json:"h,omitempty" cbor:"0,keyasint,omitempty"` // deprecated - moved to Details struct
	KernelVersion string `json:"k,omitempty" cbor:"1,keyasint,omitempty"` // deprecated - moved to Details struct
	Cores         int    `json:"c,omitzero" cbor:"2,keyasint,omitzero"`   // deprecated - moved to Details struct
	// Threads is needed in Info struct to calculate load average thresholds
	Threads       int     `json:"t,omitzero" cbor:"3,keyasint,omitempty"`
	CpuModel      string  `json:"m,omitempty" cbor:"4,keyasint,omitempty"` // deprecated - moved to Details struct
	Uptime        uint64  `json:"u" cbor:"5,keyasint"`
	Cpu           float64 `json:"cpu" cbor:"6,keyasint"`
	MemPct        float64 `json:"mp" cbor:"7,keyasint"`
	DiskPct       float64 `json:"dp" cbor:"8,keyasint"`
	Bandwidth     float64 `json:"b,omitzero" cbor:"9,keyasint"` // deprecated in favor of BandwidthBytes
	AgentVersion  string  `json:"v" cbor:"10,keyasint"`
	Podman        bool    `json:"p,omitzero" cbor:"11,keyasint,omitempty"` // deprecated - moved to Details struct
	GpuPct        float64 `json:"g,omitzero" cbor:"12,keyasint,omitempty"`
	DashboardTemp float64 `json:"dt,omitzero" cbor:"13,keyasint,omitempty"`
	Os            Os      `json:"os,omitzero" cbor:"14,keyasint,omitempty"` // deprecated - moved to Details struct
	// cbor keys 15-17 were LoadAvg1/5/15 (removed) - do not reuse

	BandwidthBytes uint64             `json:"bb" cbor:"18,keyasint"`
	LoadAvg        [3]float64         `json:"la,omitempty" cbor:"19,keyasint"`
	ConnectionType ConnectionType     `json:"ct,omitzero" cbor:"20,keyasint,omitempty,omitzero"`
	ExtraFsPct     map[string]float64 `json:"efs,omitempty" cbor:"21,keyasint,omitempty"`
	Services       []uint16           `json:"sv,omitempty" cbor:"22,keyasint,omitempty"`  // [totalServices, numFailedServices]
	Battery        Battery            `json:"bat,omitzero" cbor:"23,keyasint,omitzero"`   // [percent, charge state]
	RootDiskName   string             `json:"rdn,omitempty" cbor:"24,keyasint,omitempty"` // custom name for root disk (set via FILESYSTEM=device__name)
	PackageUpdates []uint16           `json:"pu,omitempty" cbor:"25,keyasint,omitempty"`  // [totalUpdates, securityUpdates, phasedUpdates] (security omitted if unknown, phased only for apt when > 0)
	WiFi           map[string]WiFi    `json:"wf,omitempty" cbor:"26,keyasint,omitempty"`  // connected Wi-Fi interfaces
	SystemdLogs    bool               `json:"jl,omitzero" cbor:"27,keyasint,omitempty"`   // agent can read the system journal
	// Proxmox is [totalGuests, runningGuests], set whenever the agent polled Proxmox VE
	// successfully (including [0, 0]), so the hub can tell an empty guest list from a failed poll.
	Proxmox []uint16 `json:"pve,omitempty" cbor:"28,keyasint,omitempty"`
	// ProxmoxConfigured is set even if the last poll failed, so the UI can keep showing Proxmox data.
	ProxmoxConfigured bool `json:"pvc,omitzero" cbor:"29,keyasint,omitempty"`
	// Containers is [runningContainers, numWithIssues], computed by the hub. Issues are
	// unhealthy running containers plus crashed stopped ones.
	Containers []uint16 `json:"cn,omitempty" cbor:"30,keyasint,omitempty"`
	// LastSeen is the unix time the hub last saved data from the agent. Set by the hub, never sent by the agent.
	LastSeen int64 `json:"ls,omitzero" cbor:"-"`

	InodesPct float64 `json:"ip,omitzero" cbor:"31,keyasint,omitzero"` // root filesystem inode used percent

	// BandwidthBytesSent and BandwidthBytesRecv are copied from Stats.Bandwidth by the hub, never sent by the agent.
	// Zero values are kept so the UI can tell an idle system from a hub that does not provide them.
	BandwidthBytesSent uint64 `json:"bs" cbor:"-"`
	BandwidthBytesRecv uint64 `json:"br" cbor:"-"`

	// SwapPct is the percentage of swap in use, computed by the hub from Stats.SwapBytes and never
	// sent by the agent. nil when the system has no swap configured.
	SwapPct *float64 `json:"sp,omitempty" cbor:"-"`
}

// Data that does not change during process lifetime and is not needed in All Systems table
type Details struct {
	Hostname      string        `cbor:"0,keyasint"`
	Kernel        string        `cbor:"1,keyasint,omitempty"`
	Cores         int           `cbor:"2,keyasint"`
	Threads       int           `cbor:"3,keyasint"`
	CpuModel      string        `cbor:"4,keyasint"`
	Os            Os            `cbor:"5,keyasint"`
	OsName        string        `cbor:"6,keyasint"`
	Arch          string        `cbor:"7,keyasint"`
	Podman        bool          `cbor:"8,keyasint,omitempty"`
	MemoryTotal   uint64        `cbor:"9,keyasint"`
	SmartInterval time.Duration `cbor:"10,keyasint,omitempty"`
	ZfsInterval   time.Duration `cbor:"11,keyasint,omitempty"` // interval for ZFS detail refresh
	Sockets       int           `cbor:"12,keyasint,omitempty"` // physical CPU packages, 0 if unknown
}

// DiskCapacityBytes returns byte counters, converting deprecated GB capacities only when absent.
// TODO: remove the GB conversion when the deprecated fields are removed.
func DiskCapacityBytes(bytes [2]uint64, total, used float64) [2]uint64 {
	if bytes == [2]uint64{} {
		const gb = 1024 * 1024 * 1024
		return [2]uint64{uint64(total * gb), uint64(used * gb)}
	}
	return bytes
}

// Final data structure to return to the hub
type CombinedData struct {
	Stats           Stats              `json:"stats" cbor:"0,keyasint"`
	Info            Info               `json:"info" cbor:"1,keyasint"`
	Containers      []*container.Stats `json:"container" cbor:"2,keyasint"`
	SystemdServices []*systemd.Service `json:"systemd,omitempty" cbor:"3,keyasint,omitempty"`
	Details         *Details           `cbor:"4,keyasint,omitempty"`
	// SystemdServicesUpdated distinguishes a fresh empty snapshot from a response
	// that omitted systemd data (for example, a short-cache dashboard request).
	SystemdServicesUpdated bool                      `json:"systemdUpdated,omitzero" cbor:"5,keyasint,omitempty"`
	Monitors               map[string]monitor.Result `cbor:"6,keyasint"`
	// Proxmox holds Proxmox VE guests on the agent's node. Only meaningful when Info.Proxmox is set.
	Proxmox []*proxmox.Guest `json:"-" cbor:"7,keyasint,omitempty"`
}
