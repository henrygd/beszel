package agent

import (
	"context"
	"errors"
	"fmt"
	"log/slog"
	"net"
	"net/http"
	"net/url"
	"os"
	"runtime"
	"slices"
	"strings"
	"sync"
	"time"

	"github.com/henrygd/beszel/agent/pve"
	"github.com/henrygd/beszel/agent/utils"
	"github.com/henrygd/beszel/internal/entities/proxmox"
)

const (
	// proxmoxResourcesTTL is how long a /cluster/resources response is reused.
	// pvestatd refreshes guest stats every 10 seconds, so polling faster than
	// this only adds load (realtime dashboards request data every second).
	proxmoxResourcesTTL = 5 * time.Second
	// proxmoxRetryInterval is how long to wait before retrying after a failed request.
	proxmoxRetryInterval = 30 * time.Second
	// proxmoxRateHold is how long a guest's last I/O rate is repeated while
	// waiting for pvestatd to refresh its stats. Short cache intervals would
	// otherwise alternate between zero and a spike.
	proxmoxRateHold = 20 * time.Second
	// proxmoxDiskSizeTTL is how often a VM's config is reread to total its disk sizes.
	proxmoxDiskSizeTTL = 10 * time.Minute
	// proxmoxDiskSizeBudget limits the time spent reading VM configs per refresh,
	// so a node with many VMs catches up over several refreshes instead of one
	// slow one.
	proxmoxDiskSizeBudget = 2 * time.Second
)

// proxmoxDetailsTimeout limits a guest details request, including any refresh it
// triggers. WebSocket requests are handled one at a time, so a slow one delays
// stats. It must also be shorter than the hub's timeout, so the hub gets the error.
var proxmoxDetailsTimeout = 8 * time.Second

// proxmoxManager collects Proxmox VE guest stats for the agent's node.
type proxmoxManager struct {
	mu           sync.Mutex
	client       *pve.Client
	nodeOverride string // PROXMOX_NODE
	node         string // resolved node name

	resources []pve.Resource // last /cluster/resources response
	fetchedAt time.Time      // when resources was fetched
	lastErr   error          // last request error, returned until retryAt
	retryAt   time.Time      // no requests are made before this time
	errLogged bool           // whether the current failure streak was logged at warn
	warned    map[string]bool

	// rates holds I/O counter state per cache interval, keyed by VMID.
	rates map[uint16]map[uint32]*proxmoxGuestRate
	// vmDisks holds the total disk size of each VM, keyed by VMID.
	vmDisks map[uint32]*proxmoxVMDisks

	now      func() time.Time
	hostname func() (string, error)
}

// proxmoxCounters are the cumulative I/O byte counters of a guest.
type proxmoxCounters struct {
	netOut, netIn, diskRead, diskWrite uint64
}

// proxmoxGuestRate tracks a guest's counters and the rates last derived from them.
type proxmoxGuestRate struct {
	counters  proxmoxCounters
	uptime    uint64    // guest uptime when counters were sampled
	sampledAt time.Time // when this sample was first seen
	netIO     [2]uint64
	diskIO    [2]uint64
}

// proxmoxVMDisks is the total size of a VM's disks, read from its config.
// Proxmox reports only the boot disk's size as a VM's maxdisk.
type proxmoxVMDisks struct {
	size      uint64    // total provisioned bytes of disks with a known size
	complete  bool      // whether every disk's size is known
	bootSize  uint64    // maxdisk reported when the config was last requested
	checkedAt time.Time // when the config was last requested
	nextCheck time.Time // when to request the config again
	ok        bool      // whether size has been read
}

// newProxmoxManager returns a manager when PROXMOX_TOKEN is set, or nil.
// The API is not contacted until the first stats request.
func newProxmoxManager() *proxmoxManager {
	token, _ := utils.GetEnv("PROXMOX_TOKEN")
	if strings.TrimSpace(token) == "" {
		return nil
	}
	rawURL, _ := utils.GetEnv("PROXMOX_URL")
	insecureTLS := proxmoxDefaultInsecureTLS(rawURL)
	if val, ok := utils.GetEnv("PROXMOX_INSECURE_TLS"); ok {
		insecureTLS = !strings.EqualFold(strings.TrimSpace(val), "false")
	}
	client, err := pve.NewClient(pve.Config{URL: rawURL, Token: token, InsecureTLS: insecureTLS})
	if err != nil {
		slog.Warn("Proxmox disabled", "err", err)
		return nil
	}
	node, _ := utils.GetEnv("PROXMOX_NODE")
	return newProxmoxManagerWithClient(client, strings.TrimSpace(node))
}

// proxmoxDefaultInsecureTLS skips certificate verification by default only for
// the local Proxmox API (self-signed cert on localhost). Remote hosts are
// verified unless PROXMOX_INSECURE_TLS=true is set, so the API token is not sent
// to an unauthenticated server.
func proxmoxDefaultInsecureTLS(rawURL string) bool {
	normalized, err := pve.NormalizeURL(rawURL)
	if err != nil {
		return false
	}
	u, err := url.Parse(normalized)
	if err != nil {
		return false
	}
	host := u.Hostname()
	if host == "localhost" {
		return true
	}
	ip := net.ParseIP(host)
	return ip != nil && ip.IsLoopback()
}

func newProxmoxManagerWithClient(client *pve.Client, node string) *proxmoxManager {
	return &proxmoxManager{
		client:       client,
		nodeOverride: node,
		warned:       make(map[string]bool),
		rates:        make(map[uint16]map[uint32]*proxmoxGuestRate),
		vmDisks:      make(map[uint32]*proxmoxVMDisks),
		now:          time.Now,
		hostname:     os.Hostname,
	}
}

// getGuests returns all guests on the local node, with I/O rates computed over
// the given cache interval. Templates are excluded.
func (pm *proxmoxManager) getGuests(cacheTimeMs uint16) ([]*proxmox.Guest, error) {
	pm.mu.Lock()
	defer pm.mu.Unlock()

	if err := pm.refresh(context.Background()); err != nil {
		return nil, err
	}

	var hostCpus float64
	var nodeKnown bool // any resource (node, guest, storage) on the node
	for i := range pm.resources {
		r := &pm.resources[i]
		if r.Node != pm.node {
			continue
		}
		nodeKnown = true
		if r.Type == "node" {
			hostCpus = float64(r.MaxCPU)
		}
	}
	if hostCpus <= 0 {
		// The node entry is missing without Sys.Audit on /nodes/<node>.
		hostCpus = float64(runtime.NumCPU())
		if nodeKnown {
			pm.warnOnce("node", "Proxmox node CPU count unavailable; using local CPU count. Grant the token the PVEAuditor role on /", "node", pm.node)
		}
	}

	rates := pm.rates[cacheTimeMs]
	if rates == nil {
		rates = make(map[uint32]*proxmoxGuestRate)
		pm.rates[cacheTimeMs] = rates
	}
	seen := make(map[uint32]struct{})

	guests := make([]*proxmox.Guest, 0, len(pm.resources))
	for i := range pm.resources {
		r := &pm.resources[i]
		if !r.IsGuest() || r.Node != pm.node || r.Template != 0 || r.VMID == 0 {
			continue
		}
		vmid := uint32(r.VMID)
		guest := &proxmox.Guest{
			VMID:    vmid,
			Name:    r.Name,
			Type:    r.Type,
			Status:  r.Status,
			MaxCpu:  utils.TwoDecimals(float64(r.MaxCPU)),
			MaxMem:  uint64(r.MaxMem),
			MaxDisk: uint64(r.MaxDisk),
			Tags:    r.Tags,
			HAState: r.HAState,
		}
		if guest.Name == "" {
			guest.Name = fmt.Sprintf("%s %d", r.Type, vmid)
		}
		if disks := pm.vmDisks[vmid]; disks != nil && disks.ok && r.Type == proxmox.TypeQemu {
			if disks.complete {
				guest.MaxDisk = disks.size
			} else {
				guest.MaxDisk = max(guest.MaxDisk, disks.size)
			}
		}
		if guest.Running() {
			seen[vmid] = struct{}{}
			guest.Cpu = utils.TwoDecimals(min(100, max(0, float64(r.CPU)*float64(r.MaxCPU)/hostCpus*100)))
			guest.Mem = uint64(r.Mem)
			guest.Disk = uint64(r.Disk)
			guest.Uptime = uint64(r.Uptime)
			guest.NetIO, guest.DiskIO = pm.updateRates(rates, vmid, r)
		}
		guests = append(guests, guest)
	}
	for vmid := range rates {
		if _, ok := seen[vmid]; !ok {
			delete(rates, vmid)
		}
	}

	if !nodeKnown && len(pm.resources) > 0 {
		pm.warnOnce("guests", "No Proxmox resources found for node; set PROXMOX_NODE if the node name differs", "node", pm.node)
	}
	return guests, nil
}

// updateRates derives per-second I/O rates for a running guest from its
// cumulative counters, using state kept for one cache interval.
//
// pvestatd publishes uptime and counters together, so uptime shows whether the
// counters are a new sample. If it advanced, unchanged counters mean the guest
// was idle. If not, the stats are stale and the baseline is kept, so I/O during
// a pvestatd stall is averaged over the stall rather than reported as a spike.
func (pm *proxmoxManager) updateRates(rates map[uint32]*proxmoxGuestRate, vmid uint32, r *pve.Resource) (netIO, diskIO [2]uint64) {
	cur := proxmoxCounters{
		netOut:    uint64(r.NetOut),
		netIn:     uint64(r.NetIn),
		diskRead:  uint64(r.DiskRead),
		diskWrite: uint64(r.DiskWrite),
	}
	uptime := uint64(r.Uptime)
	at := pm.fetchedAt

	prev, ok := rates[vmid]
	// A new guest, a restart, or counters going backwards resets the baseline.
	if !ok || uptime < prev.uptime || cur.netOut < prev.counters.netOut || cur.netIn < prev.counters.netIn ||
		cur.diskRead < prev.counters.diskRead || cur.diskWrite < prev.counters.diskWrite {
		rates[vmid] = &proxmoxGuestRate{counters: cur, uptime: uptime, sampledAt: at}
		return
	}

	// Uptime measures the time between samples more accurately than the clock,
	// which includes the delay before we see each sample.
	elapsed := float64(uptime - prev.uptime)
	if elapsed == 0 {
		if cur == prev.counters {
			if at.Sub(prev.sampledAt) >= proxmoxRateHold {
				prev.netIO, prev.diskIO = [2]uint64{}, [2]uint64{}
			}
			return prev.netIO, prev.diskIO
		}
		// Counters moved without uptime, so fall back to the clock.
		if elapsed = at.Sub(prev.sampledAt).Seconds(); elapsed <= 0 {
			return prev.netIO, prev.diskIO
		}
	}
	rate := func(cur, prev uint64) uint64 { return uint64(float64(cur-prev) / elapsed) }
	prev.netIO = [2]uint64{rate(cur.netOut, prev.counters.netOut), rate(cur.netIn, prev.counters.netIn)}
	prev.diskIO = [2]uint64{rate(cur.diskRead, prev.counters.diskRead), rate(cur.diskWrite, prev.counters.diskWrite)}
	prev.counters, prev.uptime, prev.sampledAt = cur, uptime, at
	return prev.netIO, prev.diskIO
}

// refresh resolves the node name and refetches resources when the cached
// response is stale. After a failure it returns the same error without making
// requests until the retry interval passes, so a broken or slow API doesn't
// stall every stats request. Callers must hold pm.mu.
func (pm *proxmoxManager) refresh(ctx context.Context) error {
	now := pm.now()
	if pm.resources != nil && now.Sub(pm.fetchedAt) < proxmoxResourcesTTL {
		return nil
	}
	if now.Before(pm.retryAt) {
		return pm.lastErr
	}

	ctx, cancel := context.WithTimeout(ctx, 10*time.Second)
	defer cancel()

	err := pm.resolveNode(ctx)
	if err == nil {
		var resources []pve.Resource
		if resources, err = pm.client.Resources(ctx); err == nil {
			pm.resources = resources
			pm.fetchedAt = pm.now()
			pm.updateVMDiskSizes(ctx)
		}
	}
	if err != nil {
		pm.lastErr = err
		pm.retryAt = now.Add(proxmoxRetryInterval)
		if !pm.errLogged {
			pm.errLogged = true
			slog.Warn("Proxmox API unavailable", "err", err)
		} else {
			slog.Debug("Proxmox API unavailable", "err", err)
		}
		return err
	}
	if pm.errLogged {
		slog.Info("Proxmox API available", "node", pm.node)
	}
	pm.lastErr, pm.retryAt, pm.errLogged = nil, time.Time{}, false
	return nil
}

// updateVMDiskSizes reads the configs of local VMs whose disk sizes are unknown,
// stale, or whose boot disk size changed, least recently requested first, within
// proxmoxDiskSizeBudget. Failed reads are retried after proxmoxRetryInterval.
// Callers must hold pm.mu.
func (pm *proxmoxManager) updateVMDiskSizes(ctx context.Context) {
	now := pm.now()
	var stale []*pve.Resource
	seen := make(map[uint32]struct{})
	for i := range pm.resources {
		r := &pm.resources[i]
		if r.Type != proxmox.TypeQemu || r.Node != pm.node || r.Template != 0 || r.VMID == 0 {
			continue
		}
		vmid := uint32(r.VMID)
		seen[vmid] = struct{}{}
		disks := pm.vmDisks[vmid]
		if disks == nil || disks.bootSize != uint64(r.MaxDisk) || !now.Before(disks.nextCheck) {
			stale = append(stale, r)
		}
	}
	for vmid := range pm.vmDisks {
		if _, ok := seen[vmid]; !ok {
			delete(pm.vmDisks, vmid)
		}
	}
	if len(stale) == 0 {
		return
	}
	checkedAt := func(r *pve.Resource) time.Time {
		if disks := pm.vmDisks[uint32(r.VMID)]; disks != nil {
			return disks.checkedAt
		}
		return time.Time{}
	}
	slices.SortStableFunc(stale, func(a, b *pve.Resource) int { return checkedAt(a).Compare(checkedAt(b)) })

	ctx, cancel := context.WithTimeout(ctx, proxmoxDiskSizeBudget)
	defer cancel()
	for i, r := range stale {
		vmid := uint32(r.VMID)
		config, err := pm.client.GuestConfig(ctx, pm.node, r.Type, vmid)
		// Out of time: read the rest on a later refresh. If the first request used
		// the whole budget, record it as failed so it can't starve the other VMs.
		if err != nil && ctx.Err() != nil && i > 0 {
			return
		}
		disks := pm.vmDisks[vmid]
		if disks == nil {
			disks = &proxmoxVMDisks{}
			pm.vmDisks[vmid] = disks
		}
		disks.bootSize, disks.checkedAt = uint64(r.MaxDisk), now
		disks.nextCheck = now.Add(proxmoxRetryInterval)
		var size uint64
		var complete bool
		if err == nil {
			size, complete, err = pve.VMDiskSize(config)
		}
		if err != nil {
			// keep the previous size, if any, until the next attempt
			pm.warnOnce("vmconfig", "Cannot read Proxmox VM config; disk size may only include the boot disk", "vmid", vmid, "err", err)
			slog.Debug("Proxmox VM config unavailable", "vmid", vmid, "err", err)
			continue
		}
		disks.size, disks.complete, disks.ok = size, complete, true
		disks.nextCheck = now.Add(proxmoxDiskSizeTTL)
	}
}

// resolveNode determines the local node name once: PROXMOX_NODE, then the node
// marked local in /cluster/status, then the short hostname (Proxmox names nodes
// after it) when the token can't read cluster status.
func (pm *proxmoxManager) resolveNode(ctx context.Context) error {
	if pm.node != "" {
		return nil
	}
	if pm.nodeOverride != "" {
		pm.node = pm.nodeOverride
		return nil
	}
	node, err := pm.client.LocalNode(ctx)
	if err == nil {
		pm.node = node
		slog.Debug("Proxmox node", "node", node)
		return nil
	}
	if !pve.IsStatus(err, http.StatusForbidden) && !errors.Is(err, pve.ErrNoLocalNode) {
		return err
	}
	host, hostErr := pm.hostname()
	host, _, _ = strings.Cut(strings.TrimSpace(host), ".")
	if hostErr != nil || host == "" {
		return fmt.Errorf("cannot determine Proxmox node name (set PROXMOX_NODE): %w", err)
	}
	pm.node = host
	slog.Debug("Proxmox node from hostname", "node", host, "err", err)
	return nil
}

// guestDetails returns live status and config for a guest on the local node.
// Options that often contain credentials are removed from the config.
func (pm *proxmoxManager) guestDetails(vmid uint32) (proxmox.GuestDetails, error) {
	ctx, cancel := context.WithTimeout(context.Background(), proxmoxDetailsTimeout)
	defer cancel()

	pm.mu.Lock()
	err := pm.refresh(ctx)
	node := pm.node
	var guestType string
	for i := range pm.resources {
		r := &pm.resources[i]
		if r.IsGuest() && r.Node == node && uint32(r.VMID) == vmid {
			guestType = r.Type
			break
		}
	}
	pm.mu.Unlock()

	if err != nil {
		return proxmox.GuestDetails{}, err
	}
	if guestType == "" {
		return proxmox.GuestDetails{}, fmt.Errorf("guest %d not found on node %s", vmid, node)
	}
	details := proxmox.GuestDetails{Type: guestType}
	if details.Status, err = pm.client.GuestStatus(ctx, node, guestType, vmid); err != nil {
		return proxmox.GuestDetails{}, err
	}
	config, err := pm.client.GuestConfig(ctx, node, guestType, vmid)
	if pve.IsStatus(err, http.StatusForbidden) {
		// Still return the status. pve-container versions before 6.1.16 deny access
		// to the config if env is set and the token lacks VM.Config.Options, instead
		// of leaving env out (https://bugzilla.proxmox.com/show_bug.cgi?id=8237).
		slog.Debug("Proxmox guest config unavailable", "vmid", vmid, "err", err)
		details.ConfigError = err.Error()
		return details, nil
	}
	if err != nil {
		return proxmox.GuestDetails{}, err
	}
	if details.Config, err = pve.RedactConfig(config); err != nil {
		return proxmox.GuestDetails{}, fmt.Errorf("invalid Proxmox guest config: %w", err)
	}
	return details, nil
}

// proxmoxUserError returns a version of err that is safe to show in the UI.
// Network errors can include internal addresses, so they're logged and replaced.
func proxmoxUserError(err error) error {
	netErr, ok := errors.AsType[net.Error](err)
	if !ok {
		return err
	}
	slog.Warn("Proxmox guest details unavailable", "err", err)
	if netErr.Timeout() {
		return errors.New("the Proxmox API did not respond in time")
	}
	return errors.New("cannot reach the Proxmox API (see the agent logs)")
}

// warnOnce logs a warning the first time key is seen.
func (pm *proxmoxManager) warnOnce(key, msg string, args ...any) {
	if pm.warned[key] {
		return
	}
	pm.warned[key] = true
	slog.Warn(msg, args...)
}

// proxmoxGuestCounts returns [total, running] for Info.Proxmox.
func proxmoxGuestCounts(guests []*proxmox.Guest) []uint16 {
	var running uint16
	for _, g := range guests {
		if g.Running() {
			running++
		}
	}
	return []uint16{uint16(min(len(guests), 65535)), running}
}
