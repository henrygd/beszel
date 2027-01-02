package mcp

import (
	"cmp"
	"context"
	"fmt"
	"math"
	"slices"
	"strings"
	"time"

	"ganigeorgiev.com/pocketbase/dbx"
	"ganigeorgiev.com/pocketbase/pocketbase/core"
	"ganigeorgiev.com/pocketbase/pocketbase/tools/types"
	"github.com/henrygd/beszel/internal/entities/container"
	"github.com/henrygd/beszel/internal/entities/system"
	"github.com/henrygd/beszel/internal/entities/systemd"
	mcpsdk "github.com/modelcontextprotocol/go-sdk/mcp"
)

// maxSamples limits historical samples returned by get_system_stats and
// maxListRecords the list sizes of the other tools, keeping responses small for
// LLM contexts.
//
// Lookbacks are limited to the retention of each stats period, so normal
// queries return at most ~90 samples (e.g. 480m over 30 days, 120m over 7
// days); maxSamples is a backstop in case retention or record intervals change.
const (
	maxSamples     = 400
	maxListRecords = 200
)

// registerTools adds the hub's read-only monitoring tools to the MCP server.
func registerTools(app core.App, server *mcpsdk.Server) {
	h := &mcphub{app: app}
	mcpsdk.AddTool(server, &mcpsdk.Tool{
		Name: "list_systems",
		Description: "List monitored systems visible to the authenticated user with tags, current CPU, memory, swap, disk, inode, bandwidth, temperature, battery, Wi-Fi signal and status. " +
			"temp_c is the highest sensor (or the agent's configured primary sensor); use get_system for all sensors. " +
			"Pass tag to list only systems with that tag (ignoring case).",
	}, h.listSystems)
	mcpsdk.AddTool(server, &mcpsdk.Tool{
		Name: "get_system",
		Description: "Get hardware details and current usage (including temperatures, GPUs, fans, battery, Wi-Fi signal, TCP connections and swap) for one system, looked up by name or id. " +
			"swap_io_bps is omitted when the agent doesn't report it.",
	}, h.getSystem)
	mcpsdk.AddTool(server, &mcpsdk.Tool{
		Name: "get_system_stats",
		Description: "Get historical metrics for one system over a time range. " +
			"Records are stored at 1m, 10m, 20m, 120m and 480m resolutions, kept for 1h, 12h, 24h, 7d and 30d respectively. " +
			"The range covers hours ending at until (default now), so a past incident can be inspected with e.g. hours=2 and until set shortly after it; " +
			"by default the finest resolution still holding the start of the range is used. " +
			"Samples are averages over each record's interval; the summary's max CPU, memory, bandwidth and disk I/O values are the peaks within those intervals, " +
			"each with the time of the record holding it (the peak falls within the interval ending at that time). " +
			"net_errors and net_discards are the number of network packet errors and discards in each record's interval, omitted when zero or not reported. " +
			"swap_pct is swap utilization, omitted when not reported. " +
			"inodes_pct is the root filesystem's inode usage, omitted when not reported.",
	}, h.getSystemStats)
	mcpsdk.AddTool(server, &mcpsdk.Tool{
		Name: "get_container_stats",
		Description: "Get historical CPU, memory, network and disk I/O usage of one system's containers over a time range: average and peak values per container, " +
			"with the time of each peak, sorted by peak CPU by default. To find which containers caused a past spike seen in get_system_stats, " +
			"set until and hours to a window around it. Pass container to also get that container's time series samples. " +
			"Resolutions and retention are the same as get_system_stats. Peaks within an interval are not stored for containers, so at resolutions coarser than 1m " +
			"their max values are the highest interval averages and short spikes appear diluted. " +
			"Disk I/O is omitted when not reported.",
	}, h.getContainerStats)
	mcpsdk.AddTool(server, &mcpsdk.Tool{
		Name: "list_containers",
		Description: "List docker/podman containers with current state, status, health, CPU, memory, network and disk I/O usage. " +
			"Stopped and crashed containers are included (with no usage); use state=crashed to find failed containers. " +
			"Omit system to search all visible systems at once; results are sorted by memory (highest first) by default, " +
			"so e.g. sort=memory with limit=5 answers 'which containers use the most memory'. " +
			"Disk I/O is omitted when not reported.",
	}, h.listContainers)
	mcpsdk.AddTool(server, &mcpsdk.Tool{
		Name:        "list_alerts",
		Description: "List the authenticated user's alert configurations (CPU, memory, disk, status, etc.) with state.",
	}, h.listAlerts)
	mcpsdk.AddTool(server, &mcpsdk.Tool{
		Name: "list_alert_events",
		Description: "List triggered/resolved alert history events for the authenticated user's alerts over a time range. " +
			"Use this to answer questions like 'what alerts fired recently and are they resolved'.",
	}, h.listAlertEvents)
	mcpsdk.AddTool(server, &mcpsdk.Tool{
		Name: "list_services",
		Description: "List systemd services and timers (names ending in .timer) with state, CPU and memory usage. " +
			"Omit system to search all visible systems at once; use state=failed to spot broken services anywhere.",
	}, h.listServices)
	mcpsdk.AddTool(server, &mcpsdk.Tool{
		Name: "get_disk_health",
		Description: "Get SMART health of physical disks (state, temperature, power-on hours) and ZFS pool status. " +
			"Omit system to check all visible systems at once; use problems_only to list only failing disks and degraded pools.",
	}, h.getDiskHealth)
	mcpsdk.AddTool(server, &mcpsdk.Tool{
		Name: "list_network_monitors",
		Description: "List network endpoint monitors (ping/tcp/http/dns) with latest latency and loss. " +
			"Omit system to list monitors of all visible systems; sort by latency or loss to find the worst endpoints.",
	}, h.listNetworkMonitors)
}

// ---------------------------------------------------------------------------
// output types

type systemSummary struct {
	Id           string              `json:"id"`
	Name         string              `json:"name"`
	Host         string              `json:"host,omitempty"`
	Status       string              `json:"status"`
	Tags         []string            `json:"tags,omitempty"`
	Cpu          float64             `json:"cpu_pct,omitzero"`
	Mem          float64             `json:"memory_pct,omitzero"`
	SwapPct      *float64            `json:"swap_pct,omitempty"`
	Disk         float64             `json:"disk_pct,omitzero"`
	Inodes       float64             `json:"inodes_pct,omitzero"`    // root filesystem
	Bandwidth    *uint64             `json:"bandwidth_bps,omitzero"` // aggregate bytes/sec
	Temp         float64             `json:"temp_c,omitzero"`        // highest sensor temperature, or the agent's PRIMARY_SENSOR if set
	LoadAvg      *[3]float64         `json:"load_avg,omitzero"`
	Updates      *updatesInfo        `json:"updates,omitempty"` // pending package updates
	Battery      *batteryInfo        `json:"battery,omitempty"`
	WiFi         map[string]wifiInfo `json:"wifi,omitempty"` // connected Wi-Fi interfaces by OS interface name
	AgentVersion string              `json:"agent_version,omitzero"`
	Uptime       uint64              `json:"uptime_seconds,omitzero"`
	LastSeen     string              `json:"last_seen,omitzero"` // RFC3339
}

// updatesInfo describes pending package updates reported by the agent
// (security is omitted when the agent cannot determine it).
type updatesInfo struct {
	Total    int  `json:"total"`
	Security *int `json:"security,omitempty"`
	Phased   int  `json:"phased,omitzero"` // apt updates held back by a phased rollout, not included in total
}

type systemDetail struct {
	systemSummary
	Port    string         `json:"port,omitempty"`
	Gpu     float64        `json:"gpu_pct,omitzero"`
	Current *systemCurrent `json:"current,omitempty"` // latest recorded sensor/usage detail
	Created string         `json:"created,omitzero"`  // RFC3339
	Server  *serverInfo    `json:"server,omitempty"`
}

// systemCurrent carries detailed current usage that is not needed in every
// listSystems entry (sensors, GPUs, extra filesystems), taken from the latest
// 1m system_stats record.
type systemCurrent struct {
	Temperatures map[string]float64        `json:"temperatures,omitempty"` // sensor -> °C
	Gpus         map[string]system.GPUData `json:"gpus,omitempty"`         // GPU id -> usage data
	Filesystems  map[string]fsSummary      `json:"filesystems,omitempty"`  // mount point -> usage
	Fans         map[string]uint16         `json:"fans,omitempty"`         // fan -> RPM
	Swap         *[2]uint64                `json:"swap_bytes,omitempty"`   // [total, used] bytes
	Tcp          *tcpConnections           `json:"tcp_connections,omitempty"`
	SwapIO       *[2]uint64                `json:"swap_io_bps,omitempty"` // [in, out], omitted when the agent doesn't report it
}

// tcpConnections holds TCP socket counts reported by Linux agents.
type tcpConnections struct {
	Established uint32 `json:"established"` // includes CLOSE_WAIT
	TimeWait    uint32 `json:"time_wait"`
	Total       uint32 `json:"total"` // all TCP sockets, including listeners and TIME_WAIT
}

type fsSummary struct {
	Total       float64 `json:"total_gb"`
	Used        float64 `json:"used_gb"`
	ReadPs      uint64  `json:"read_bps,omitzero"`
	WritePs     uint64  `json:"write_bps,omitzero"`
	InodesTotal uint64  `json:"inodes_total,omitzero"`
	InodesUsed  *uint64 `json:"inodes_used,omitempty"` // omitted when the filesystem doesn't report inodes
}

type batteryInfo struct {
	Percent uint8  `json:"percent"`
	State   string `json:"state,omitempty"` // empty, full, charging, discharging or idle
}

// batteryStateNames maps the battery charge state reported by the agent
// (agent/battery state constants) to names; unknown states are omitted.
var batteryStateNames = map[uint8]string{
	1: "empty",
	2: "full",
	3: "charging",
	4: "discharging",
	5: "idle",
}

type wifiInfo struct {
	SSID   string   `json:"ssid,omitempty"`
	Signal *float64 `json:"signal_dbm,omitempty"`   // omitted when the OS can't supply RSSI
	AP     bool     `json:"access_point,omitempty"` // signal_dbm is the average RSSI of associated clients
}

type serverInfo struct {
	Hostname string  `json:"hostname,omitempty"`
	Kernel   string  `json:"kernel,omitempty"`
	CpuModel string  `json:"cpu_model,omitempty"`
	Os       string  `json:"os,omitempty"`
	Arch     string  `json:"arch,omitempty"`
	Cores    int     `json:"cores,omitzero"`
	Threads  int     `json:"threads,omitzero"`
	Sockets  int     `json:"sockets,omitzero"`
	Memory   *uint64 `json:"memory_bytes,omitzero"` // total
	Podman   bool    `json:"podman,omitzero"`
}

type statsSummary struct {
	Count            int         `json:"count"`
	AvgCpu           float64     `json:"avg_cpu_pct"`
	MaxCpu           float64     `json:"max_cpu_pct"`
	MaxCpuTime       string      `json:"max_cpu_time,omitempty"` // RFC3339
	AvgMem           float64     `json:"avg_memory_pct"`
	MaxMem           float64     `json:"max_memory_pct"`
	MaxMemTime       string      `json:"max_memory_time,omitempty"` // RFC3339
	AvgSwap          *float64    `json:"avg_swap_pct,omitempty"`
	MaxSwap          *float64    `json:"max_swap_pct,omitempty"`
	AvgDisk          float64     `json:"avg_disk_pct"`
	MaxDisk          float64     `json:"max_disk_pct"`
	AvgInodes        *float64    `json:"avg_inodes_pct,omitempty"` // over records with inode data
	MaxInodes        *float64    `json:"max_inodes_pct,omitempty"`
	AvgBandwidth     *[2]float64 `json:"avg_bandwidth_bps,omitzero"`  // [sent, recv]
	MaxBandwidth     *[2]float64 `json:"max_bandwidth_bps,omitzero"`  // [sent, recv]
	MaxBandwidthTime [2]string   `json:"max_bandwidth_time,omitzero"` // [sent, recv] RFC3339, empty if zero
	AvgDiskIO        *[2]float64 `json:"avg_disk_io_bps,omitzero"`    // [read, write]
	MaxDiskIO        *[2]float64 `json:"max_disk_io_bps,omitzero"`    // [read, write]
	MaxDiskIOTime    [2]string   `json:"max_disk_io_time,omitzero"`   // [read, write] RFC3339, empty if zero
}

type statsSample struct {
	Time      string   `json:"time"` // RFC3339
	Cpu       float64  `json:"cpu_pct"`
	Mem       float64  `json:"memory_pct"`
	SwapPct   *float64 `json:"swap_pct,omitempty"`
	Disk      float64  `json:"disk_pct"`
	Inodes    *float64 `json:"inodes_pct,omitempty"` // omitted when not reported
	NetSent   uint64   `json:"net_sent_bps,omitzero"`
	NetRecv   uint64   `json:"net_recv_bps,omitzero"`
	NetErrors uint64   `json:"net_errors,omitzero"`   // events in the interval, all interfaces and directions
	NetDrops  uint64   `json:"net_discards,omitzero"` // events in the interval, all interfaces and directions
	DiskRead  uint64   `json:"disk_read_bps,omitzero"`
	DiskWrite uint64   `json:"disk_write_bps,omitzero"`
}

type alertSummary struct {
	Id        string   `json:"id"`
	System    string   `json:"system"` // system id; see systems map in the list result
	Name      string   `json:"name"`
	Value     *float64 `json:"value,omitempty"`
	Min       *float64 `json:"min,omitempty"`
	Triggered bool     `json:"triggered,omitzero"`
	State     any      `json:"state,omitempty"` // per-monitor state object of network monitor alerts
	Created   string   `json:"created,omitempty"`
	Updated   string   `json:"updated,omitempty"`
}

// ---------------------------------------------------------------------------
// helpers

// listVisibleSystems returns up to maxListRecords systems visible to the auth
// record, sorted by name, plus whether more exist beyond the cap.
func (h *mcphub) listVisibleSystems(auth *core.Record) ([]*core.Record, bool, error) {
	filter, params := visibleSystemsFilter(auth)
	return h.findLimited("systems", filter, "name", maxListRecords, params)
}

// listVisibleSystemsWithTag is listVisibleSystems for only the systems with a
// tag, ignoring case. Filters can't match values inside a JSON array, so it
// loads every visible system and filters them here.
func (h *mcphub) listVisibleSystemsWithTag(auth *core.Record, tag string) ([]*core.Record, bool, error) {
	filter, params := visibleSystemsFilter(auth)
	records, err := h.app.FindRecordsByFilter("systems", filter, "name", 0, 0, params)
	if err != nil {
		return nil, false, err
	}
	records = slices.DeleteFunc(records, func(record *core.Record) bool {
		return !slices.ContainsFunc(record.GetStringSlice("tags"), func(t string) bool { return strings.EqualFold(t, tag) })
	})
	if len(records) > maxListRecords {
		return records[:maxListRecords], true, nil
	}
	return records, false, nil
}

// visibleSystemsFilter returns the filter for systems visible to the auth record.
func visibleSystemsFilter(auth *core.Record) (string, dbx.Params) {
	if auth.IsSuperuser() || shareAllSystems() {
		return "", nil
	}
	return "users.id ?= {:uid}", dbx.Params{"uid": auth.Id}
}

// newSystemSummary builds the common fields from a system record.
func newSystemSummary(record *core.Record) systemSummary {
	s := systemSummary{
		Id:     record.Id,
		Name:   record.GetString("name"),
		Host:   record.GetString("host"),
		Status: record.GetString("status"),
		Tags:   record.GetStringSlice("tags"),
	}
	var info system.Info
	if err := record.UnmarshalJSONField("info", &info); err == nil {
		s.Cpu = info.Cpu
		s.Mem = info.MemPct
		s.SwapPct = info.SwapPct
		s.Disk = info.DiskPct
		s.Inodes = info.InodesPct
		s.AgentVersion = info.AgentVersion
		s.Temp = info.DashboardTemp
		s.Uptime = info.Uptime
		// not the updated field, which also changes when the system is edited or paused
		if info.LastSeen > 0 {
			s.LastSeen = time.Unix(info.LastSeen, 0).UTC().Format(time.RFC3339)
		}
		if info.BandwidthBytes > 0 {
			bandwidth := info.BandwidthBytes
			s.Bandwidth = &bandwidth
		} else if info.Bandwidth > 0 {
			// deprecated MB/s field sent by older agents
			bandwidth := uint64(info.Bandwidth * 1024 * 1024)
			s.Bandwidth = &bandwidth
		}
		if loadAvg := info.LoadAvg; loadAvg != [3]float64{} {
			s.LoadAvg = &loadAvg
		}
		if len(info.PackageUpdates) > 0 {
			updates := &updatesInfo{Total: int(info.PackageUpdates[0])}
			if len(info.PackageUpdates) > 1 {
				security := int(info.PackageUpdates[1])
				updates.Security = &security
			}
			if len(info.PackageUpdates) > 2 {
				updates.Phased = int(info.PackageUpdates[2])
			}
			s.Updates = updates
		}
		if info.Battery != (system.Battery{}) {
			s.Battery = &batteryInfo{Percent: info.Battery[0], State: batteryStateNames[info.Battery[1]]}
		}
		if len(info.WiFi) > 0 {
			s.WiFi = make(map[string]wifiInfo, len(info.WiFi))
			for iface, wifi := range info.WiFi {
				s.WiFi[iface] = wifiInfo{SSID: wifi.SSID, Signal: wifi.Signal, AP: wifi.AP}
			}
		}
	}
	return s
}

// ---------------------------------------------------------------------------
// tools

type noParams struct{}

type listSystemsParams struct {
	Tag string `json:"tag,omitempty" jsonschema:"only systems with this tag (case-insensitive)"`
}

// listSystems returns all visible systems with current usage.
func (h *mcphub) listSystems(ctx context.Context, req *mcpsdk.CallToolRequest, params listSystemsParams) (*mcpsdk.CallToolResult, systemList, error) {
	auth, err := h.authRecord(ctx)
	if err != nil {
		return nil, systemList{}, err
	}
	var records []*core.Record
	var hasMore bool
	if tag := strings.TrimSpace(params.Tag); tag != "" {
		records, hasMore, err = h.listVisibleSystemsWithTag(auth, tag)
	} else {
		records, hasMore, err = h.listVisibleSystems(auth)
	}
	if err != nil {
		return nil, systemList{}, err
	}
	systems := make([]systemSummary, 0, len(records))
	for _, record := range records {
		systems = append(systems, newSystemSummary(record))
	}
	return nil, systemList{Count: len(systems), Truncated: hasMore, Systems: systems}, nil
}

type systemList struct {
	Count     int             `json:"count"`
	Truncated bool            `json:"truncated,omitzero"` // more systems exist beyond the returned cap
	Systems   []systemSummary `json:"systems"`
}

type getSystemParams struct {
	System string `json:"system" jsonschema:"system name or id"`
}

// getSystem returns details for one system.
func (h *mcphub) getSystem(ctx context.Context, req *mcpsdk.CallToolRequest, params getSystemParams) (*mcpsdk.CallToolResult, systemDetail, error) {
	auth, err := h.authRecord(ctx)
	if err != nil {
		return nil, systemDetail{}, err
	}
	record, err := h.resolveSystem(auth, params.System)
	if err != nil {
		return nil, systemDetail{}, err
	}
	detail := systemDetail{
		systemSummary: newSystemSummary(record),
		Port:          record.GetString("port"),
		Created:       record.GetDateTime("created").Time().UTC().Format(time.RFC3339),
	}
	var info system.Info
	if err := record.UnmarshalJSONField("info", &info); err == nil {
		detail.Gpu = info.GpuPct
	}
	// detailed current metrics from the latest 1m system_stats record
	if latest, err := h.app.FindRecordsByFilter("system_stats", "system = {:system} && type = {:type}", "-created", 1, 0,
		dbx.Params{"system": record.Id, "type": "1m"}); err == nil && len(latest) > 0 {
		current, err := systemCurrentFromStats(latest[0])
		if err != nil {
			h.app.Logger().Warn("MCP: failed to decode system stats", "system", record.Id, "err", err)
		}
		detail.Current = current
	}
	// hardware details reported by the agent
	if detailsRecord, err := h.app.FindRecordById("system_details", record.Id); err == nil {
		si := &serverInfo{
			Hostname: detailsRecord.GetString("hostname"),
			Kernel:   detailsRecord.GetString("kernel"),
			CpuModel: detailsRecord.GetString("cpu"),
			Arch:     detailsRecord.GetString("arch"),
			Cores:    detailsRecord.GetInt("cores"),
			Threads:  detailsRecord.GetInt("threads"),
			Sockets:  detailsRecord.GetInt("sockets"),
			Podman:   detailsRecord.GetBool("podman"),
		}
		si.Os = detailsRecord.GetString("os_name")
		if mem := detailsRecord.GetFloat("memory"); mem > 0 {
			si.Memory = new(uint64)
			*si.Memory = uint64(mem)
		}
		detail.Server = si
	}
	return nil, detail, nil
}

// systemCurrentFromStats extracts detailed current metrics from a system_stats
// record, returning nil when it holds nothing useful or can't be decoded.
func systemCurrentFromStats(record *core.Record) (*systemCurrent, error) {
	var s system.Stats
	if err := record.UnmarshalJSONField("stats", &s); err != nil {
		return nil, err
	}
	current := &systemCurrent{SwapIO: s.SwapIO}
	if len(s.Temperatures) > 0 {
		current.Temperatures = s.Temperatures
	}
	if len(s.GPUData) > 0 {
		current.Gpus = s.GPUData
	}
	if len(s.Fans) > 0 {
		current.Fans = s.Fans
	}
	if s.SwapBytes != [2]uint64{} {
		current.Swap = &s.SwapBytes
	}
	if s.TcpConnections != [3]uint32{} {
		current.Tcp = &tcpConnections{
			Established: s.TcpConnections[0],
			TimeWait:    s.TcpConnections[1],
			Total:       s.TcpConnections[2],
		}
	}
	if len(s.ExtraFs) > 0 {
		filesystems := make(map[string]fsSummary, len(s.ExtraFs))
		for name, fs := range s.ExtraFs {
			if fs == nil {
				continue
			}
			summary := fsSummary{Total: fs.DiskTotal, Used: fs.DiskUsed}
			if fs.DiskBytes[0] > 0 {
				// Keep the existing GiB units without rounding small filesystems to zero.
				const gib = 1 << 30
				summary.Total = float64(fs.DiskBytes[0]) / gib
				summary.Used = float64(fs.DiskBytes[1]) / gib
			}
			summary.ReadPs, summary.WritePs = fs.DiskReadBytes, fs.DiskWriteBytes
			// deprecated MB/s fields from agents < 0.13.0
			if summary.ReadPs == 0 && (fs.DiskReadPs > 0 || fs.DiskWritePs > 0) {
				summary.ReadPs = uint64(fs.DiskReadPs * 1024 * 1024)
				summary.WritePs = uint64(fs.DiskWritePs * 1024 * 1024)
			}
			if fs.InodesTotal > 0 {
				used := uint64(fs.InodesUsed)
				summary.InodesTotal, summary.InodesUsed = uint64(fs.InodesTotal), &used
			}
			filesystems[name] = summary
		}
		current.Filesystems = filesystems
	}
	if current.Temperatures == nil && current.Gpus == nil && current.Filesystems == nil &&
		current.Fans == nil && current.Swap == nil && current.Tcp == nil && current.SwapIO == nil {
		return nil, nil
	}
	return current, nil
}

// historyParams are the time range params of the history tools.
type historyParams struct {
	Period string  `json:"period,omitzero" jsonschema:"record resolution: one of 1m, 10m, 20m, 120m or 480m (default: the finest resolution that still holds the start of the range)"`
	Hours  float64 `json:"hours,omitzero" jsonschema:"length of the range in hours, ending at until (1-720, default 24)"`
	Until  string  `json:"until,omitzero" jsonschema:"end of the range as an RFC3339 time, e.g. 2026-01-02T15:04:05Z (default: now)"`
}

type getSystemStatsParams struct {
	System string `json:"system" jsonschema:"system name or id"`
	historyParams
}

// statsPeriods lists the stored system_stats resolutions with their retention
// (see records.deleteOldSystemStats), from finest to coarsest.
var statsPeriods = []struct {
	period    string
	retention time.Duration
	label     string // human readable retention
}{
	{"1m", time.Hour, "1 hour"},
	{"10m", 12 * time.Hour, "12 hours"},
	{"20m", 24 * time.Hour, "24 hours"},
	{"120m", 7 * 24 * time.Hour, "7 days"},
	{"480m", 30 * 24 * time.Hour, "30 days"},
}

// maxStatsHours is the longest lookback, matching the 480m retention.
const maxStatsHours = 720

type systemStats struct {
	System  string        `json:"system"`
	Period  string        `json:"period"`
	From    string        `json:"from"` // RFC3339
	To      string        `json:"to"`   // RFC3339
	Note    string        `json:"note,omitempty"`
	Summary statsSummary  `json:"summary"`
	Samples []statsSample `json:"samples"`
}

// resolvePeriod validates the period param against the stored resolutions and
// returns it with its retention and retention label. Without a period, the
// finest resolution whose retention reaches back far enough is used (like the
// web UI chart ranges).
func resolvePeriod(period string, reach time.Duration) (string, time.Duration, string, error) {
	for _, p := range statsPeriods {
		if period == p.period || (period == "" && reach <= p.retention) {
			return p.period, p.retention, p.label, nil
		}
	}
	if period == "" {
		last := statsPeriods[len(statsPeriods)-1]
		return last.period, last.retention, last.label, nil
	}
	return "", 0, "", fmt.Errorf("invalid period %q: must be one of 1m, 10m, 20m, 120m, 480m", period)
}

// statsRange is the resolved time range and resolution of a history query.
type statsRange struct {
	period string
	from   time.Time
	to     time.Time
	note   string // explains a range shortened to the period's retention
}

// resolve validates the history params. The range ends at until (default now,
// later times are capped to now) and spans hours. Without a period, the finest
// resolution whose retention still holds the start of the range is used; a
// range reaching further back than its period's retention is shortened, with a
// note explaining why.
func (p historyParams) resolve(now time.Time) (statsRange, error) {
	hours := p.Hours
	if hours <= 0 {
		hours = 24
	}
	hours = min(hours, maxStatsHours)
	to := now
	if p.Until != "" {
		until, err := time.Parse(time.RFC3339, p.Until)
		if err != nil {
			return statsRange{}, fmt.Errorf("invalid until %q: must be an RFC3339 time such as 2026-01-02T15:04:05Z", p.Until)
		}
		if until.Before(now) {
			to = until.UTC()
		}
	}
	from := to.Add(-time.Duration(hours * float64(time.Hour)))
	period, retention, retentionLabel, err := resolvePeriod(p.Period, now.Sub(from))
	if err != nil {
		return statsRange{}, err
	}
	r := statsRange{period: period, from: from, to: to}
	if oldest := now.Add(-retention); from.Before(oldest) {
		r.from = oldest
		switch {
		case !oldest.Before(to):
			r.from = to
			r.note = fmt.Sprintf("%s records are only kept for %s, so this range holds no data", period, retentionLabel)
		case p.Period != "":
			r.note = fmt.Sprintf("%s records are only kept for %s, so the range was shortened; omit period to pick a resolution covering %g hours",
				period, retentionLabel, hours)
		default:
			r.note = fmt.Sprintf("records are only kept for %s, so the range was shortened", retentionLabel)
		}
	}
	return r, nil
}

// joinNotes joins non-empty notes of a history result.
func joinNotes(notes ...string) string {
	return strings.Join(slices.DeleteFunc(notes, func(note string) bool { return note == "" }), "; ")
}

// getSystemStats returns historical samples and a summary for one system.
func (h *mcphub) getSystemStats(ctx context.Context, req *mcpsdk.CallToolRequest, params getSystemStatsParams) (*mcpsdk.CallToolResult, systemStats, error) {
	auth, err := h.authRecord(ctx)
	if err != nil {
		return nil, systemStats{}, err
	}
	rng, err := params.resolve(time.Now().UTC())
	if err != nil {
		return nil, systemStats{}, err
	}
	record, err := h.resolveSystem(auth, params.System)
	if err != nil {
		return nil, systemStats{}, err
	}
	result := systemStats{
		System: record.GetString("name"),
		Period: rng.period,
		From:   rng.from.Format(time.RFC3339),
		To:     rng.to.Format(time.RFC3339),
		Note:   rng.note,
		// empty array rather than null when there are no records
		Samples: []statsSample{},
	}
	records, err := h.findStatsRecords("system_stats", record.Id, rng)
	if err != nil {
		return nil, systemStats{}, err
	}
	if len(records) == 0 {
		result.Note = joinNotes(rng.note, fmt.Sprintf("no %s records in this range (the system may be new, down or paused)", rng.period))
		return nil, result, nil
	}
	// decode stats records once; records that fail to decode are skipped
	decoded := make([]decodedStat, 0, len(records))
	var decodeErr error
	for _, statsRecord := range records {
		var s system.Stats
		if err := statsRecord.UnmarshalJSONField("stats", &s); err != nil {
			decodeErr = err
			continue
		}
		decoded = append(decoded, decodedStat{
			time:  statsRecord.GetDateTime("created").Time().UTC().Format(time.RFC3339),
			stats: s,
		})
	}
	// report skipped records so an empty or partial result is not mistaken
	// for missing data
	if skipped := len(records) - len(decoded); skipped > 0 {
		h.app.Logger().Warn("MCP: failed to decode system stats", "system", record.Id, "skipped", skipped, "err", decodeErr)
		result.Note = joinNotes(result.Note, fmt.Sprintf("%d of %d records could not be decoded and were skipped", skipped, len(records)))
	}
	// build samples (down-sampled by even stride past the maxSamples backstop)
	stride := 1
	if len(decoded) > maxSamples {
		stride = (len(decoded) + maxSamples - 1) / maxSamples
	}
	samples := make([]statsSample, 0, len(decoded)/stride)
	for i, item := range decoded {
		if i%stride != 0 {
			continue
		}
		samples = append(samples, newStatsSample(item.time, item.stats))
	}
	result.Samples = samples
	result.Summary = summarizeStats(decoded)
	return nil, result, nil
}

// findStatsRecords returns the records of a stats collection (system_stats or
// container_stats) of one system within the range, oldest first.
func (h *mcphub) findStatsRecords(collection string, systemId string, rng statsRange) ([]*core.Record, error) {
	return h.app.FindRecordsByFilter(collection,
		"system = {:system} && type = {:period} && created >= {:from} && created <= {:to}", "created", 0, 0,
		dbx.Params{
			"system": systemId,
			"period": rng.period,
			"from":   rng.from.Format(types.DefaultDateLayout),
			"to":     rng.to.Format(types.DefaultDateLayout),
		})
}

// decodedStat pairs a system_stats record's creation time with its stats,
// decoded once for both samples and summary.
type decodedStat struct {
	time  string
	stats system.Stats
}

// newStatsSample converts a stats struct into the tool's sample output,
// migrating deprecated fields (MB/s) from older agents to bytes/s.
func newStatsSample(recordTime string, s system.Stats) statsSample {
	sample := statsSample{
		Time: recordTime,
		Cpu:  s.Cpu, Mem: s.MemPct, SwapPct: s.SwapUsedPct(), Disk: s.DiskPct,
	}
	if s.InodesTotal > 0 {
		pct := math.Round(s.InodesUsed/s.InodesTotal*100*100) / 100
		sample.Inodes = &pct
	}
	switch {
	case s.Bandwidth[0] > 0 || s.Bandwidth[1] > 0:
		sample.NetSent, sample.NetRecv = s.Bandwidth[0], s.Bandwidth[1]
	case s.NetworkSent > 0 || s.NetworkRecv > 0:
		// deprecated MB/s fields
		sample.NetSent = uint64(s.NetworkSent * 1024 * 1024)
		sample.NetRecv = uint64(s.NetworkRecv * 1024 * 1024)
	}
	switch {
	case s.DiskIO[0] > 0 || s.DiskIO[1] > 0:
		sample.DiskRead, sample.DiskWrite = s.DiskIO[0], s.DiskIO[1]
	case s.DiskReadPs > 0 || s.DiskWritePs > 0:
		// deprecated MB/s fields
		sample.DiskRead = uint64(s.DiskReadPs * 1024 * 1024)
		sample.DiskWrite = uint64(s.DiskWritePs * 1024 * 1024)
	}
	for _, counts := range s.NetworkInterfaceErrors {
		sample.NetErrors += counts[0] + counts[1]
		sample.NetDrops += counts[2] + counts[3]
	}
	return sample
}

// peakMemPct returns the stored peak memory usage of a rollup record as a
// percentage of total memory, or 0 if the record holds no peak (1m records).
// Records created before 0.21.1 only hold the deprecated GB fields.
func peakMemPct(s system.Stats) float64 {
	const gb = 1024 * 1024 * 1024
	total, maxUsed := float64(s.MemBytes[0]), float64(s.MaxMemBytes)
	if total == 0 {
		total = s.Mem * gb
	}
	if maxUsed == 0 {
		maxUsed = s.MaxMem * gb
	}
	if total == 0 || maxUsed == 0 {
		return 0
	}
	return math.Round(maxUsed/total*100*100) / 100
}

// summarizeStats computes aggregate metrics over the decoded records.
func summarizeStats(decoded []decodedStat) statsSummary {
	summary := statsSummary{Count: len(decoded)}
	if len(decoded) == 0 {
		return summary
	}
	var avgBandwidth, maxBandwidth, avgDiskIO, maxDiskIO [2]float64
	var swapSum, swapMax, swapCount float64
	var inodesSum, inodesMax, inodesCount float64
	count := float64(len(decoded))
	for _, item := range decoded {
		s := item.stats
		// records coarser than 1m hold window averages, with the peaks within
		// each window stored separately
		summary.AvgCpu += s.Cpu
		if peak := max(s.Cpu, s.MaxCpu); summary.MaxCpuTime == "" || peak > summary.MaxCpu {
			summary.MaxCpu, summary.MaxCpuTime = peak, item.time
		}
		summary.AvgMem += s.MemPct
		if peak := max(s.MemPct, peakMemPct(s)); summary.MaxMemTime == "" || peak > summary.MaxMem {
			summary.MaxMem, summary.MaxMemTime = peak, item.time
		}
		summary.AvgDisk += s.DiskPct
		summary.MaxDisk = max(summary.MaxDisk, s.DiskPct)
		// sample conversion applies the deprecated-field fallbacks
		sample := newStatsSample("", s)
		if sample.SwapPct != nil {
			swapSum += *sample.SwapPct
			swapMax = max(swapMax, *sample.SwapPct)
			swapCount++
		}
		if sample.Inodes != nil {
			inodesSum += *sample.Inodes
			inodesMax = max(inodesMax, *sample.Inodes)
			inodesCount++
		}
		avgBandwidth[0] += float64(sample.NetSent)
		avgBandwidth[1] += float64(sample.NetRecv)
		avgDiskIO[0] += float64(sample.DiskRead)
		avgDiskIO[1] += float64(sample.DiskWrite)
		// stored peaks, including the deprecated MB/s fields of records created by older hubs
		peakBandwidth := [2]float64{
			max(float64(sample.NetSent), float64(s.MaxBandwidth[0]), s.MaxNetworkSent*1024*1024),
			max(float64(sample.NetRecv), float64(s.MaxBandwidth[1]), s.MaxNetworkRecv*1024*1024),
		}
		peakDiskIO := [2]float64{
			max(float64(sample.DiskRead), float64(s.MaxDiskIO[0])),
			max(float64(sample.DiskWrite), float64(s.MaxDiskIO[1])),
		}
		for i := range 2 {
			if peakBandwidth[i] > maxBandwidth[i] {
				maxBandwidth[i], summary.MaxBandwidthTime[i] = peakBandwidth[i], item.time
			}
			if peakDiskIO[i] > maxDiskIO[i] {
				maxDiskIO[i], summary.MaxDiskIOTime[i] = peakDiskIO[i], item.time
			}
		}
	}
	f := func(v [2]float64) *[2]float64 { return &v }
	summary.AvgCpu /= count
	summary.AvgMem /= count
	summary.AvgDisk /= count
	if swapCount > 0 {
		summary.AvgSwap, summary.MaxSwap = new(swapSum/swapCount), &swapMax
	}
	if inodesCount > 0 {
		avgInodes := inodesSum / inodesCount
		summary.AvgInodes, summary.MaxInodes = &avgInodes, &inodesMax
	}
	summary.AvgBandwidth = f([2]float64{avgBandwidth[0] / count, avgBandwidth[1] / count})
	summary.MaxBandwidth = f(maxBandwidth)
	summary.AvgDiskIO = f([2]float64{avgDiskIO[0] / count, avgDiskIO[1] / count})
	summary.MaxDiskIO = f(maxDiskIO)
	return summary
}

type containerSummary struct {
	Name            string  `json:"name"`
	System          string  `json:"system,omitempty"` // system name (only when listing across systems)
	Image           string  `json:"image,omitempty"`
	State           string  `json:"state"`            // running, stopped or crashed
	Status          string  `json:"status,omitempty"` // docker status text, e.g. "Up 3 hours"
	Health          string  `json:"health,omitempty"` // starting, healthy or unhealthy (omitted without a health check)
	Cpu             float64 `json:"cpu_pct,omitzero"`
	Mem             float64 `json:"mem_mb,omitzero"`
	Net             uint64  `json:"net_bps,omitzero"`        // sent + received bytes/sec
	DiskRead        *uint64 `json:"disk_read_bps,omitempty"` // omitted when not reported
	DiskWrite       *uint64 `json:"disk_write_bps,omitempty"`
	Ports           string  `json:"ports,omitempty"`
	UpdateAvailable bool    `json:"update_available,omitzero"`
}

type containerList struct {
	System     string             `json:"system,omitempty"` // set when filtered to one system
	Count      int                `json:"count"`
	Truncated  bool               `json:"truncated,omitzero"` // more containers match beyond the limit
	Containers []containerSummary `json:"containers"`
}

type listContainersParams struct {
	scopeParams
	Sort   string `json:"sort,omitzero" jsonschema:"one of memory, cpu, net, disk_read, disk_write or name (default memory, highest first)"`
	Name   string `json:"name,omitzero" jsonschema:"only containers whose name contains this text"`
	Health string `json:"health,omitzero" jsonschema:"only containers with this health check state: none, starting, healthy or unhealthy"`
	State  string `json:"state,omitzero" jsonschema:"only containers in this state: running, stopped (cleanly stopped, paused or created) or crashed (exited with an error code, restarting or dead)"`
}

var containerSorts = sortOptions{
	{"memory", "-memory,name"},
	{"cpu", "-cpu,name"},
	{"net", "-net,name"},
	{"disk_read", "-diskRead,name"},
	{"disk_write", "-diskWrite,name"},
	{"name", "name"},
}

// containerStateFilters are the record filters of the list_containers state
// param. They match containerState, which applies the hub's rules in
// container.IsStoppedStatus and container.IsCrashedStatus to the docker status
// text, so a filter can be applied in the query (before the limit).
var containerStateFilters = map[string]string{
	"running": `(status = "" || (status ~ "Up%" && status !~ "%(Paused)"))`,
	// not running and not crashed (filters have no negation operator)
	"stopped": `(status != "" && (status !~ "Up%" || status ~ "%(Paused)") && ` +
		`status !~ "Restarting%" && status !~ "Dead%" && ` +
		`(status !~ "Exited (%" || status ~ "Exited (0)%" || status ~ "Exited (143)%"))`,
	"crashed": `(status ~ "Restarting%" || status ~ "Dead%" || ` +
		`(status ~ "Exited (%" && status !~ "Exited (0)%" && status !~ "Exited (143)%"))`,
}

// containerState returns the state name of a container from its docker status text.
func containerState(status string) string {
	switch {
	case !container.IsStoppedStatus(status):
		return "running"
	case container.IsCrashedStatus(status):
		return "crashed"
	}
	return "stopped"
}

// containerHealthNames maps the stored container.DockerHealth values to names
// (none is omitted from the output).
var containerHealthNames = map[uint8]string{
	container.DockerHealthStarting:  "starting",
	container.DockerHealthHealthy:   "healthy",
	container.DockerHealthUnhealthy: "unhealthy",
}

// listContainers returns current container usage from the containers
// collection, for one system or across all visible systems.
func (h *mcphub) listContainers(ctx context.Context, req *mcpsdk.CallToolRequest, params listContainersParams) (*mcpsdk.CallToolResult, containerList, error) {
	auth, err := h.authRecord(ctx)
	if err != nil {
		return nil, containerList{}, err
	}
	sort, err := containerSorts.resolve(params.Sort, "memory")
	if err != nil {
		return nil, containerList{}, err
	}
	scope, err := h.systemScope(auth, params.System)
	if err != nil {
		return nil, containerList{}, err
	}
	var conditions []string
	if params.Name != "" {
		conditions = append(conditions, "name ~ {:name}")
		scope.params["name"] = params.Name
	}
	if params.Health != "" {
		health, ok := container.DockerHealthStrings[params.Health]
		if !ok {
			return nil, containerList{}, fmt.Errorf("invalid health %q: must be one of none, starting, healthy, unhealthy", params.Health)
		}
		conditions = append(conditions, "health = {:health}")
		scope.params["health"] = health
	}
	if params.State != "" {
		filter, ok := containerStateFilters[params.State]
		if !ok {
			return nil, containerList{}, fmt.Errorf("invalid state %q: must be one of running, stopped, crashed", params.State)
		}
		conditions = append(conditions, filter)
	}
	records, hasMore, err := h.findLimited("containers", scope.and(conditions...), sort, params.limit(), scope.params)
	if err != nil {
		return nil, containerList{}, err
	}
	names := scope.systemNames(h, records)
	result := containerList{System: scope.system, Count: len(records), Truncated: hasMore,
		Containers: make([]containerSummary, 0, len(records))}
	for _, record := range records {
		status := record.GetString("status")
		summary := containerSummary{
			Name:            record.GetString("name"),
			System:          names[record.GetString("system")],
			Image:           record.GetString("image"),
			State:           containerState(status),
			Status:          status,
			Health:          containerHealthNames[uint8(record.GetInt("health"))],
			Cpu:             record.GetFloat("cpu"),
			Mem:             record.GetFloat("memory"),
			Net:             uint64(record.GetFloat("net")),
			Ports:           record.GetString("ports"),
			UpdateAvailable: record.GetBool("updatable"),
		}
		if record.GetBool("diskIo") {
			read, write := uint64(record.GetFloat("diskRead")), uint64(record.GetFloat("diskWrite"))
			summary.DiskRead, summary.DiskWrite = &read, &write
		}
		result.Containers = append(result.Containers, summary)
	}
	return nil, result, nil
}

// listAlerts returns the authenticated user's alerts (all alerts for superusers).
func (h *mcphub) listAlerts(ctx context.Context, req *mcpsdk.CallToolRequest, _ noParams) (*mcpsdk.CallToolResult, alertList, error) {
	auth, err := h.authRecord(ctx)
	if err != nil {
		return nil, alertList{}, err
	}
	params := dbx.Params{}
	filter := ""
	if !auth.IsSuperuser() {
		filter = "user = {:uid}"
		params["uid"] = auth.Id
	}
	records, hasMore, err := h.findLimited("alerts", filter, "-updated", maxListRecords, params)
	if err != nil {
		return nil, alertList{}, err
	}
	result := alertList{Count: len(records), Truncated: hasMore, Alerts: make([]alertSummary, 0, len(records))}
	if len(records) == 0 {
		return nil, result, nil
	}
	// resolve system names referenced by the returned alerts
	result.Systems = h.resolveSystemNames(records)
	for _, record := range records {
		alert := alertSummary{
			Id:        record.Id,
			System:    record.GetString("system"),
			Name:      record.GetString("name"),
			Triggered: record.GetBool("triggered"),
			Created:   record.GetDateTime("created").Time().UTC().Format(time.RFC3339),
			Updated:   record.GetDateTime("updated").Time().UTC().Format(time.RFC3339),
		}
		// alerts.state is a JSON field (a state object for network monitor
		// alerts), passed through as structured JSON; stored null stays nil
		// and is omitted
		var state any
		if err := record.UnmarshalJSONField("state", &state); err == nil {
			alert.State = state
		}
		if value := record.GetFloat("value"); value != 0 {
			alert.Value = &value
		}
		if min := record.GetFloat("min"); min != 0 {
			alert.Min = &min
		}
		result.Alerts = append(result.Alerts, alert)
	}
	return nil, result, nil
}

type alertList struct {
	Count     int               `json:"count"`
	Truncated bool              `json:"truncated,omitzero"` // more alerts exist beyond the returned cap
	Systems   map[string]string `json:"systems,omitempty"`  // system id -> name
	Alerts    []alertSummary    `json:"alerts"`
}

// ---------------------------------------------------------------------------
// system-scoped helpers

// resolveSystemNames maps the system ids referenced by records to their names
// (returns nil when nothing could be resolved).
func (h *mcphub) resolveSystemNames(records []*core.Record) map[string]string {
	ids := make([]string, 0, len(records))
	for _, record := range records {
		if id := record.GetString("system"); id != "" && !slices.Contains(ids, id) {
			ids = append(ids, id)
		}
	}
	if len(ids) == 0 {
		return nil
	}
	systemRecords, err := h.app.FindRecordsByIds("systems", ids)
	if err != nil {
		return nil
	}
	names := make(map[string]string, len(systemRecords))
	for _, systemRecord := range systemRecords {
		names[systemRecord.Id] = systemRecord.GetString("name")
	}
	return names
}

// scopeParams are the common params of tools listing system-scoped records,
// for one system or across all systems visible to the user.
type scopeParams struct {
	System string `json:"system,omitzero" jsonschema:"system name or id (default: all systems visible to the user)"`
	Limit  int    `json:"limit,omitzero" jsonschema:"maximum number of results (1-200, default 200)"`
}

// limit returns the requested result limit, clamped to maxListRecords.
func (p scopeParams) limit() int {
	if p.Limit <= 0 || p.Limit > maxListRecords {
		return maxListRecords
	}
	return p.Limit
}

// recordScope filters system-scoped records (with a system relation field) to
// one resolved system or to every system visible to the auth record.
type recordScope struct {
	filter string
	params dbx.Params
	system string // name of the selected system; empty for all visible systems
}

// systemScope resolves the scope of a system-scoped query. An empty system
// selects all systems visible to the auth record, matching the collection
// rules (system.users or SHARE_ALL_SYSTEMS; superusers see everything).
func (h *mcphub) systemScope(auth *core.Record, system string) (recordScope, error) {
	if system != "" {
		record, err := h.resolveSystem(auth, system)
		if err != nil {
			return recordScope{}, err
		}
		return recordScope{
			filter: "system = {:system}",
			params: dbx.Params{"system": record.Id},
			system: record.GetString("name"),
		}, nil
	}
	scope := recordScope{params: dbx.Params{}}
	if !auth.IsSuperuser() && !shareAllSystems() {
		scope.filter = "system.users.id ?= {:uid}"
		scope.params["uid"] = auth.Id
	}
	return scope, nil
}

// and returns the scope filter combined with additional conditions.
func (s recordScope) and(conditions ...string) string {
	if s.filter != "" {
		conditions = append([]string{s.filter}, conditions...)
	}
	return strings.Join(conditions, " && ")
}

// systemNames resolves the system names of records listed across systems; it
// returns nil for a single-system scope, whose name is reported once.
func (s recordScope) systemNames(h *mcphub, records []*core.Record) map[string]string {
	if s.system != "" {
		return nil
	}
	return h.resolveSystemNames(records)
}

// findLimited returns up to limit records matching the filter, plus whether
// more records match beyond the limit.
func (h *mcphub) findLimited(collection string, filter string, sort string, limit int, params dbx.Params) ([]*core.Record, bool, error) {
	records, err := h.app.FindRecordsByFilter(collection, filter, sort, limit+1, 0, params)
	if err != nil {
		return nil, false, err
	}
	if len(records) > limit {
		return records[:limit], true, nil
	}
	return records, false, nil
}

// sortOptions maps the sort param values of a tool to record sort expressions.
type sortOptions []struct {
	name string
	expr string
}

// resolve returns the sort expression of the named option (or of fallback
// when name is empty).
func (o sortOptions) resolve(name string, fallback string) (string, error) {
	if name == "" {
		name = fallback
	}
	names := make([]string, 0, len(o))
	for _, option := range o {
		if option.name == name {
			return option.expr, nil
		}
		names = append(names, option.name)
	}
	return "", fmt.Errorf("invalid sort %q: must be one of %s", name, strings.Join(names, ", "))
}

// ---------------------------------------------------------------------------
// list_alert_events

type alertEventParams struct {
	Hours float64 `json:"hours,omitzero" jsonschema:"how many hours to look back (1-720, default 168 = 7 days)"`
}

// listAlertEvents returns triggered/resolved alert history events. History is
// scoped to the authenticated user's alerts like the alerts collection rules;
// superusers see all events.
func (h *mcphub) listAlertEvents(ctx context.Context, req *mcpsdk.CallToolRequest, params alertEventParams) (*mcpsdk.CallToolResult, alertEventList, error) {
	auth, err := h.authRecord(ctx)
	if err != nil {
		return nil, alertEventList{}, err
	}
	hours := params.Hours
	if hours <= 0 {
		hours = 168
	}
	if hours > 720 {
		hours = 720
	}
	now := time.Now().UTC()
	queryParams := dbx.Params{
		"from": now.Add(-time.Duration(hours * float64(time.Hour))).Format(types.DefaultDateLayout),
	}
	filter := "created >= {:from}"
	if !auth.IsSuperuser() {
		filter = "user = {:uid} && created >= {:from}"
		queryParams["uid"] = auth.Id
	}
	records, hasMore, err := h.findLimited("alerts_history", filter, "-created", maxListRecords, queryParams)
	if err != nil {
		return nil, alertEventList{}, err
	}
	result := alertEventList{Count: len(records), Truncated: hasMore, Events: make([]alertEvent, 0, len(records))}
	if len(records) == 0 {
		return nil, result, nil
	}
	result.Systems = h.resolveSystemNames(records)
	for _, record := range records {
		event := alertEvent{
			Id:          record.Id,
			System:      record.GetString("system"),
			Name:        record.GetString("name"),
			MonitorName: record.GetString("monitor_name"),
			TriggeredAt: record.GetDateTime("created").Time().UTC().Format(time.RFC3339),
		}
		if value := record.GetFloat("value"); value != 0 {
			event.Value = &value
		}
		// resolved stays unset while the event is ongoing
		if resolved := record.GetDateTime("resolved"); !resolved.IsZero() {
			event.ResolvedAt = resolved.Time().UTC().Format(time.RFC3339)
		}
		result.Events = append(result.Events, event)
	}
	return nil, result, nil
}

type alertEvent struct {
	Id          string   `json:"id"`
	System      string   `json:"system"` // system id; see systems map
	Name        string   `json:"name"`   // alert name (CPU, Memory, StatusFailedServices, ...)
	MonitorName string   `json:"monitor_name,omitempty"`
	Value       *float64 `json:"value,omitempty" jsonschema:"for system alerts (CPU, Memory, Disk, Temperature, ...) the configured alert threshold, not the measured value; for NetworkMonitorLoss the observed packet loss % and for NetworkMonitorCert the days left until the certificate expires (negative once expired)"`
	TriggeredAt string   `json:"triggered_at"` // RFC3339
	ResolvedAt  string   `json:"resolved_at,omitempty"`
}

type alertEventList struct {
	Count     int               `json:"count"`
	Truncated bool              `json:"truncated,omitzero"`
	Systems   map[string]string `json:"systems,omitempty"` // system id -> name
	Events    []alertEvent      `json:"events"`
}

// ---------------------------------------------------------------------------
// list_services

// serviceStateNames maps the systemd.ServiceState enum values (stored
// numerically in systemd_services records) to their systemd names.
var serviceStateNames = map[uint]string{
	uint(systemd.StatusActive):       "active",
	uint(systemd.StatusInactive):     "inactive",
	uint(systemd.StatusFailed):       "failed",
	uint(systemd.StatusActivating):   "activating",
	uint(systemd.StatusDeactivating): "deactivating",
	uint(systemd.StatusReloading):    "reloading",
}

// serviceSubStateNames maps the systemd.ServiceSubState enum values.
var serviceSubStateNames = map[uint]string{
	uint(systemd.SubStateDead):    "dead",
	uint(systemd.SubStateRunning): "running",
	uint(systemd.SubStateExited):  "exited",
	uint(systemd.SubStateFailed):  "failed",
	uint(systemd.SubStateUnknown): "unknown",
	uint(systemd.SubStateWaiting): "waiting",
	uint(systemd.SubStateElapsed): "elapsed",
}

type listServicesParams struct {
	scopeParams
	Sort  string `json:"sort,omitzero" jsonschema:"one of name, cpu or memory (default name; cpu and memory sort highest first)"`
	Name  string `json:"name,omitzero" jsonschema:"only services whose name contains this text"`
	State string `json:"state,omitzero" jsonschema:"only services in this state: active, inactive, failed, activating, deactivating or reloading"`
}

var serviceSorts = sortOptions{
	{"name", "name"},
	{"cpu", "-cpu,name"},
	{"memory", "-memory,name"},
}

// listServices returns the systemd services reported by the agents, for one
// system or across all visible systems.
func (h *mcphub) listServices(ctx context.Context, req *mcpsdk.CallToolRequest, params listServicesParams) (*mcpsdk.CallToolResult, serviceList, error) {
	auth, err := h.authRecord(ctx)
	if err != nil {
		return nil, serviceList{}, err
	}
	sort, err := serviceSorts.resolve(params.Sort, "name")
	if err != nil {
		return nil, serviceList{}, err
	}
	scope, err := h.systemScope(auth, params.System)
	if err != nil {
		return nil, serviceList{}, err
	}
	var conditions []string
	if params.Name != "" {
		conditions = append(conditions, "name ~ {:name}")
		scope.params["name"] = params.Name
	}
	if params.State != "" {
		state, ok := serviceStateValue(params.State)
		if !ok {
			return nil, serviceList{}, fmt.Errorf("invalid state %q: must be one of active, inactive, failed, activating, deactivating, reloading", params.State)
		}
		conditions = append(conditions, "state = {:state}")
		scope.params["state"] = state
	}
	records, hasMore, err := h.findLimited("systemd_services", scope.and(conditions...), sort, params.limit(), scope.params)
	if err != nil {
		return nil, serviceList{}, err
	}
	names := scope.systemNames(h, records)
	result := serviceList{System: scope.system, Count: len(records), Truncated: hasMore,
		Services: make([]serviceSummary, 0, len(records))}
	for _, serviceRecord := range records {
		service := serviceSummary{
			Name:   serviceRecord.GetString("name"),
			System: names[serviceRecord.GetString("system")],
			State:  serviceStateNames[uint(serviceRecord.GetInt("state"))],
			Sub:    serviceSubStateNames[uint(serviceRecord.GetInt("sub"))],
			Cpu:    serviceRecord.GetFloat("cpu"),
		}
		if peak := serviceRecord.GetFloat("cpuPeak"); peak > 0 {
			service.CpuPeak = peak
		}
		if mem := serviceRecord.GetFloat("memory"); mem > 0 {
			service.Mem = new(uint64)
			*service.Mem = uint64(mem)
		}
		if memPeak := serviceRecord.GetFloat("memPeak"); memPeak > 0 {
			service.MemPeak = new(uint64)
			*service.MemPeak = uint64(memPeak)
		}
		// updated is stored as unix milliseconds by the hub
		if updatedMs := serviceRecord.GetInt64("updated"); updatedMs > 0 {
			service.Updated = time.UnixMilli(updatedMs).UTC().Format(time.RFC3339)
		}
		result.Services = append(result.Services, service)
	}
	return nil, result, nil
}

// serviceStateValue returns the stored value of a systemd state name.
func serviceStateValue(name string) (uint, bool) {
	for value, stateName := range serviceStateNames {
		if stateName == name {
			return value, true
		}
	}
	return 0, false
}

type serviceSummary struct {
	Name    string  `json:"name"`
	System  string  `json:"system,omitempty"` // system name (only when listing across systems)
	State   string  `json:"state"`            // active, inactive, failed, activating, deactivating, reloading
	Sub     string  `json:"sub,omitempty"`
	Cpu     float64 `json:"cpu_pct,omitzero"`
	CpuPeak float64 `json:"cpu_peak_pct,omitzero"`
	Mem     *uint64 `json:"mem_bytes,omitzero"`
	MemPeak *uint64 `json:"mem_peak_bytes,omitzero"`
	Updated string  `json:"updated,omitempty"` // RFC3339
}

type serviceList struct {
	System    string           `json:"system,omitempty"` // set when filtered to one system
	Count     int              `json:"count"`
	Truncated bool             `json:"truncated,omitzero"` // more services match beyond the limit
	Services  []serviceSummary `json:"services"`
}

// ---------------------------------------------------------------------------
// get_disk_health

type diskHealthParams struct {
	scopeParams
	ProblemsOnly bool `json:"problems_only,omitzero" jsonschema:"only SMART devices in WARNING or FAILED state and ZFS pools that are not ONLINE"`
}

// getDiskHealth returns SMART device and ZFS pool health, for one system or
// across all visible systems.
func (h *mcphub) getDiskHealth(ctx context.Context, req *mcpsdk.CallToolRequest, params diskHealthParams) (*mcpsdk.CallToolResult, diskHealth, error) {
	auth, err := h.authRecord(ctx)
	if err != nil {
		return nil, diskHealth{}, err
	}
	scope, err := h.systemScope(auth, params.System)
	if err != nil {
		return nil, diskHealth{}, err
	}
	result := diskHealth{System: scope.system}
	// SMART devices refreshed periodically from the agent
	var smartConditions []string
	if params.ProblemsOnly {
		smartConditions = append(smartConditions, `(state = "WARNING" || state = "FAILED")`)
	}
	smartRecords, smartMore, err := h.findLimited("smart_devices", scope.and(smartConditions...), "name", params.limit(), scope.params)
	if err != nil {
		return nil, diskHealth{}, err
	}
	// ZFS pool details
	var poolConditions []string
	if params.ProblemsOnly {
		poolConditions = append(poolConditions, `health != "ONLINE" && health != ""`)
	}
	poolRecords, poolsMore, err := h.findLimited("zfs_pools", scope.and(poolConditions...), "name", params.limit(), scope.params)
	if err != nil {
		return nil, diskHealth{}, err
	}
	result.Truncated = smartMore || poolsMore
	names := scope.systemNames(h, append(slices.Clone(smartRecords), poolRecords...))
	result.Smart = make([]smartDevice, 0, len(smartRecords))
	for _, smartRecord := range smartRecords {
		device := smartDevice{
			Name:     smartRecord.GetString("name"),
			System:   names[smartRecord.GetString("system")],
			Model:    smartRecord.GetString("model"),
			State:    smartRecord.GetString("state"), // SMART status, e.g. PASSED
			Type:     smartRecord.GetString("type"),
			Serial:   smartRecord.GetString("serial"),
			Firmware: smartRecord.GetString("firmware"),
		}
		if capacity := smartRecord.GetFloat("capacity"); capacity > 0 {
			device.Capacity = new(uint64)
			*device.Capacity = uint64(capacity)
		}
		if temp := smartRecord.GetFloat("temp"); temp > 0 {
			device.TempC = new(float64)
			*device.TempC = temp
		}
		if hours := smartRecord.GetFloat("hours"); hours > 0 {
			device.PowerOnHours = new(uint64)
			*device.PowerOnHours = uint64(hours)
		}
		if cycles := smartRecord.GetFloat("cycles"); cycles > 0 {
			device.PowerCycles = new(uint64)
			*device.PowerCycles = uint64(cycles)
		}
		result.Smart = append(result.Smart, device)
	}
	result.ZfsPools = make([]zfsPool, 0, len(poolRecords))
	for _, poolRecord := range poolRecords {
		pool := zfsPool{
			Name:        poolRecord.GetString("name"),
			System:      names[poolRecord.GetString("system")],
			DisplayName: poolRecord.GetString("display_name"),
			Health:      poolRecord.GetString("health"), // ONLINE, DEGRADED, FAULTED, ...
			Updated:     poolRecord.GetDateTime("updated").Time().UTC().Format(time.RFC3339),
		}
		for field, target := range map[string]**uint64{
			"size": &pool.Size, "alloc": &pool.Alloc, "free": &pool.Free,
		} {
			if value := poolRecord.GetFloat(field); value > 0 {
				*target = new(uint64)
				**target = uint64(value)
			}
		}
		result.ZfsPools = append(result.ZfsPools, pool)
	}
	return nil, result, nil
}

type smartDevice struct {
	Name         string   `json:"name"`             // device name, e.g. nvme0n1
	System       string   `json:"system,omitempty"` // system name (only when listing across systems)
	Model        string   `json:"model,omitempty"`
	State        string   `json:"state,omitempty"` // SMART status: PASSED, WARNING, FAILED or UNKNOWN
	Type         string   `json:"type,omitempty"`  // disk type, e.g. ssd
	Serial       string   `json:"serial,omitempty"`
	Firmware     string   `json:"firmware,omitempty"`
	Capacity     *uint64  `json:"capacity_bytes,omitzero"`
	TempC        *float64 `json:"temp_c,omitzero"`
	PowerOnHours *uint64  `json:"power_on_hours,omitzero"`
	PowerCycles  *uint64  `json:"power_cycles,omitzero"`
}

type zfsPool struct {
	Name        string  `json:"name"`
	System      string  `json:"system,omitempty"` // system name (only when listing across systems)
	DisplayName string  `json:"display_name,omitempty"`
	Health      string  `json:"health,omitempty"` // ONLINE, DEGRADED, FAULTED, ...
	Size        *uint64 `json:"size_bytes,omitzero"`
	Alloc       *uint64 `json:"alloc_bytes,omitzero"`
	Free        *uint64 `json:"free_bytes,omitzero"`
	Updated     string  `json:"updated,omitempty"` // RFC3339
}

type diskHealth struct {
	System    string        `json:"system,omitempty"`   // set when filtered to one system
	Truncated bool          `json:"truncated,omitzero"` // more devices or pools match beyond the limit
	Smart     []smartDevice `json:"smart_devices"`
	ZfsPools  []zfsPool     `json:"zfs_pools"`
}

// ---------------------------------------------------------------------------
// list_network_monitors

type listNetworkMonitorsParams struct {
	scopeParams
	Sort string `json:"sort,omitzero" jsonschema:"one of target, latency or loss (default target; latency and loss sort highest first)"`
}

var networkMonitorSorts = sortOptions{
	{"target", "target"},
	{"latency", "-res,target"},
	{"loss", "-loss1h,target"},
}

// listNetworkMonitors returns the endpoint monitors, for one system or across
// all visible systems, with the latest and 1h aggregated latency/loss stored
// by the hub.
func (h *mcphub) listNetworkMonitors(ctx context.Context, req *mcpsdk.CallToolRequest, params listNetworkMonitorsParams) (*mcpsdk.CallToolResult, networkMonitorList, error) {
	auth, err := h.authRecord(ctx)
	if err != nil {
		return nil, networkMonitorList{}, err
	}
	sort, err := networkMonitorSorts.resolve(params.Sort, "target")
	if err != nil {
		return nil, networkMonitorList{}, err
	}
	scope, err := h.systemScope(auth, params.System)
	if err != nil {
		return nil, networkMonitorList{}, err
	}
	records, hasMore, err := h.findLimited("network_monitors", scope.and(), sort, params.limit(), scope.params)
	if err != nil {
		return nil, networkMonitorList{}, err
	}
	names := scope.systemNames(h, records)
	result := networkMonitorList{System: scope.system, Count: len(records), Truncated: hasMore,
		Monitors: make([]networkMonitor, 0, len(records))}
	for _, monitorRecord := range records {
		monitor := networkMonitor{
			Name:     monitorRecord.GetString("name"),
			Target:   monitorRecord.GetString("target"),
			System:   names[monitorRecord.GetString("system")],
			Protocol: monitorRecord.GetString("protocol"), // icmp, tcp, http or dns
			Port:     uint16(monitorRecord.GetInt("port")),
			Enabled:  monitorRecord.GetBool("enabled"),
		}
		monitor.Latency = microsecondsToMs(monitorRecord.GetFloat("res"))
		monitor.LatencyAvg1h = microsecondsToMs(monitorRecord.GetFloat("resAvg1h"))
		monitor.LatencyMax1h = microsecondsToMs(monitorRecord.GetFloat("resMax1h"))
		if loss := monitorRecord.GetFloat("loss1h"); loss > 0 {
			monitor.Loss1h = &loss
		}
		if updated := monitorRecord.GetDateTime("updated"); !updated.IsZero() {
			monitor.Updated = updated.Time().UTC().Format(time.RFC3339)
		}
		result.Monitors = append(result.Monitors, monitor)
	}
	return nil, result, nil
}

// microsecondsToMs converts a stored network monitor response time (agents
// report microseconds, see monitor.Result) to milliseconds, returning nil for
// missing values.
func microsecondsToMs(us float64) *float64 {
	if us <= 0 {
		return nil
	}
	ms := us / 1000
	return &ms
}

type networkMonitor struct {
	Name         string   `json:"name,omitempty"`
	Target       string   `json:"target"`
	System       string   `json:"system,omitempty"`   // system name (only when listing across systems)
	Protocol     string   `json:"protocol,omitempty"` // icmp, tcp, http or dns
	Port         uint16   `json:"port,omitzero"`
	Enabled      bool     `json:"enabled"`
	Latency      *float64 `json:"latency_ms,omitzero"` // latest average response
	LatencyAvg1h *float64 `json:"latency_avg_1h_ms,omitzero"`
	LatencyMax1h *float64 `json:"latency_max_1h_ms,omitzero"`
	Loss1h       *float64 `json:"loss_pct_1h,omitzero"` // packet loss % over the last hour
	Updated      string   `json:"updated,omitempty"`    // RFC3339
}

type networkMonitorList struct {
	System    string           `json:"system,omitempty"` // set when filtered to one system
	Count     int              `json:"count"`
	Truncated bool             `json:"truncated,omitzero"` // more monitors exist beyond the limit
	Monitors  []networkMonitor `json:"monitors"`
}

// ---------------------------------------------------------------------------
// get_container_stats

type getContainerStatsParams struct {
	System    string `json:"system" jsonschema:"system name or id"`
	Container string `json:"container,omitzero" jsonschema:"only containers whose name contains this text; their time series samples are included too"`
	Sort      string `json:"sort,omitzero" jsonschema:"one of cpu, memory, net, disk_read or disk_write (by peak value, highest first; default cpu)"`
	Limit     int    `json:"limit,omitzero" jsonschema:"maximum number of containers (1-200, default 200)"`
	historyParams
}

var containerHistorySorts = sortOptions{
	{"cpu", "cpu"},
	{"memory", "memory"},
	{"net", "net"},
	{"disk_read", "disk_read"},
	{"disk_write", "disk_write"},
}

type containerStatsResult struct {
	System     string             `json:"system"`
	Period     string             `json:"period"`
	From       string             `json:"from"` // RFC3339
	To         string             `json:"to"`   // RFC3339
	Note       string             `json:"note,omitempty"`
	Count      int                `json:"count"`
	Truncated  bool               `json:"truncated,omitzero"` // more containers match beyond the limit
	Containers []containerHistory `json:"containers"`
}

// containerHistory summarizes one container's usage over the range.
type containerHistory struct {
	Name          string            `json:"name"`
	SampleCount   int               `json:"sample_count"` // records the container appears in
	AvgCpu        float64           `json:"avg_cpu_pct"`
	MaxCpu        float64           `json:"max_cpu_pct"`
	MaxCpuTime    string            `json:"max_cpu_time"` // RFC3339
	AvgMem        float64           `json:"avg_mem_mb"`
	MaxMem        float64           `json:"max_mem_mb"`
	MaxMemTime    string            `json:"max_mem_time"`         // RFC3339
	AvgNet        float64           `json:"avg_net_bps,omitzero"` // sent + received
	MaxNet        uint64            `json:"max_net_bps,omitzero"`
	MaxNetTime    string            `json:"max_net_time,omitempty"`    // RFC3339
	AvgDiskIO     *[2]float64       `json:"avg_disk_io_bps,omitempty"` // [read, write] over records with disk I/O data
	MaxDiskIO     *[2]uint64        `json:"max_disk_io_bps,omitempty"` // [read, write]
	MaxDiskIOTime [2]string         `json:"max_disk_io_time,omitzero"` // [read, write] RFC3339, empty if zero
	Samples       []containerSample `json:"samples,omitempty"`         // only when filtered by container
	diskIOCount   int               // records with disk I/O data
}

type containerSample struct {
	Time   string     `json:"time"` // RFC3339
	Cpu    float64    `json:"cpu_pct"`
	Mem    float64    `json:"mem_mb"`
	Net    uint64     `json:"net_bps,omitzero"`      // sent + received
	DiskIO *[2]uint64 `json:"disk_io_bps,omitempty"` // [read, write], omitted when not reported
}

// containerNetBytes returns a container's sent + received bytes/sec,
// converting the deprecated MB/s fields of older agents.
func containerNetBytes(c *container.Stats) uint64 {
	if net := c.Bandwidth[0] + c.Bandwidth[1]; net > 0 {
		return net
	}
	return uint64((c.NetworkSent + c.NetworkRecv) * 1024 * 1024)
}

// add records one container sample in the history.
func (c *containerHistory) add(sample containerSample, keepSamples bool) {
	c.SampleCount++
	c.AvgCpu += sample.Cpu
	c.AvgMem += sample.Mem
	c.AvgNet += float64(sample.Net)
	if c.MaxCpuTime == "" || sample.Cpu > c.MaxCpu {
		c.MaxCpu, c.MaxCpuTime = sample.Cpu, sample.Time
	}
	if c.MaxMemTime == "" || sample.Mem > c.MaxMem {
		c.MaxMem, c.MaxMemTime = sample.Mem, sample.Time
	}
	if sample.Net > c.MaxNet {
		c.MaxNet, c.MaxNetTime = sample.Net, sample.Time
	}
	if sample.DiskIO != nil {
		if c.diskIOCount == 0 {
			c.AvgDiskIO, c.MaxDiskIO = &[2]float64{}, &[2]uint64{}
		}
		c.diskIOCount++
		for i, value := range sample.DiskIO {
			c.AvgDiskIO[i] += float64(value)
			if value > c.MaxDiskIO[i] {
				c.MaxDiskIO[i], c.MaxDiskIOTime[i] = value, sample.Time
			}
		}
	}
	if keepSamples {
		c.Samples = append(c.Samples, sample)
	}
}

// finish turns the accumulated sums into averages and down-samples the time
// series past the maxSamples backstop.
func (c *containerHistory) finish() {
	count := float64(c.SampleCount)
	c.AvgCpu /= count
	c.AvgMem /= count
	c.AvgNet /= count
	if c.AvgDiskIO != nil {
		c.AvgDiskIO[0] /= float64(c.diskIOCount)
		c.AvgDiskIO[1] /= float64(c.diskIOCount)
	}
	if len(c.Samples) > maxSamples {
		stride := (len(c.Samples) + maxSamples - 1) / maxSamples
		samples := make([]containerSample, 0, maxSamples)
		for i := 0; i < len(c.Samples); i += stride {
			samples = append(samples, c.Samples[i])
		}
		c.Samples = samples
	}
}

// getContainerStats returns per-container usage history of one system, with
// average and peak values, sorted by peak usage.
func (h *mcphub) getContainerStats(ctx context.Context, req *mcpsdk.CallToolRequest, params getContainerStatsParams) (*mcpsdk.CallToolResult, containerStatsResult, error) {
	auth, err := h.authRecord(ctx)
	if err != nil {
		return nil, containerStatsResult{}, err
	}
	sortBy, err := containerHistorySorts.resolve(params.Sort, "cpu")
	if err != nil {
		return nil, containerStatsResult{}, err
	}
	rng, err := params.resolve(time.Now().UTC())
	if err != nil {
		return nil, containerStatsResult{}, err
	}
	record, err := h.resolveSystem(auth, params.System)
	if err != nil {
		return nil, containerStatsResult{}, err
	}
	result := containerStatsResult{
		System:     record.GetString("name"),
		Period:     rng.period,
		From:       rng.from.Format(time.RFC3339),
		To:         rng.to.Format(time.RFC3339),
		Note:       rng.note,
		Containers: []containerHistory{},
	}
	records, err := h.findStatsRecords("container_stats", record.Id, rng)
	if err != nil {
		return nil, containerStatsResult{}, err
	}
	if len(records) == 0 {
		result.Note = joinNotes(rng.note, fmt.Sprintf("no %s container records in this range (the system may have no containers, or be new, down or paused)", rng.period))
		return nil, result, nil
	}
	filter := strings.ToLower(params.Container)
	histories := map[string]*containerHistory{}
	var decodeErr error
	skipped := 0
	for _, statsRecord := range records {
		var containers []*container.Stats
		if err := statsRecord.UnmarshalJSONField("stats", &containers); err != nil {
			decodeErr = err
			skipped++
			continue
		}
		recordTime := statsRecord.GetDateTime("created").Time().UTC().Format(time.RFC3339)
		for _, c := range containers {
			if c == nil || (filter != "" && !strings.Contains(strings.ToLower(c.Name), filter)) {
				continue
			}
			history := histories[c.Name]
			if history == nil {
				history = &containerHistory{Name: c.Name}
				histories[c.Name] = history
			}
			history.add(containerSample{Time: recordTime, Cpu: c.Cpu, Mem: c.Mem, Net: containerNetBytes(c), DiskIO: c.DiskIO}, filter != "")
		}
	}
	if skipped > 0 {
		h.app.Logger().Warn("MCP: failed to decode container stats", "system", record.Id, "skipped", skipped, "err", decodeErr)
		result.Note = joinNotes(result.Note, fmt.Sprintf("%d of %d records could not be decoded and were skipped", skipped, len(records)))
	}
	if len(histories) == 0 && filter != "" {
		result.Note = joinNotes(result.Note, fmt.Sprintf("no containers matching %q in this range", params.Container))
	}
	for _, history := range histories {
		history.finish()
		result.Containers = append(result.Containers, *history)
	}
	peak := func(c containerHistory) float64 {
		switch sortBy {
		case "memory":
			return c.MaxMem
		case "net":
			return float64(c.MaxNet)
		case "disk_read", "disk_write":
			if c.MaxDiskIO == nil {
				return -1 // after idle containers
			}
			if sortBy == "disk_read" {
				return float64(c.MaxDiskIO[0])
			}
			return float64(c.MaxDiskIO[1])
		}
		return c.MaxCpu
	}
	slices.SortFunc(result.Containers, func(a, b containerHistory) int {
		if order := cmp.Compare(peak(b), peak(a)); order != 0 {
			return order
		}
		return strings.Compare(a.Name, b.Name)
	})
	limit := scopeParams{Limit: params.Limit}.limit()
	if len(result.Containers) > limit {
		result.Containers = result.Containers[:limit]
		result.Truncated = true
	}
	result.Count = len(result.Containers)
	return nil, result, nil
}
