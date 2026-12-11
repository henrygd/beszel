// Package agent implements the Beszel monitoring agent that collects and serves system metrics.
//
// The agent runs on monitored systems and communicates collected data
// to the Beszel hub for centralized monitoring and alerting.
package agent

import (
	"context"
	"errors"
	"fmt"
	"log/slog"
	"net"
	"os/signal"
	"strings"
	"sync"
	"sync/atomic"
	"syscall"
	"time"

	"github.com/gliderlabs/ssh"
	"github.com/henrygd/beszel"
	"github.com/henrygd/beszel/agent/deltatracker"
	"github.com/henrygd/beszel/agent/health"
	"github.com/henrygd/beszel/agent/utils"
	"github.com/henrygd/beszel/internal/common"
	"github.com/henrygd/beszel/internal/entities/system"
)

const defaultDataCacheTimeMs uint16 = 60_000

// healthRefreshInterval is how often Start refreshes the health file while the SSH server listens.
var healthRefreshInterval = 90 * time.Second

type Agent struct {
	sync.Mutex                                                                      // Used to lock agent while collecting data
	debug                     bool                                                  // true if LOG_LEVEL is set to debug
	zfs                       bool                                                  // true if system has arcstats
	memCalc                   string                                                // Memory calculation formula
	forceUseCgroup            bool                                                  // Explicitly use the cgroup mount root for CPU accounting
	fsNames                   []string                                              // List of filesystem device names being monitored
	fsStats                   map[string]*system.FsStats                            // Keeps track of disk stats for each filesystem
	diskPrev                  map[uint16]map[string]prevDisk                        // Previous disk I/O counters per cache interval
	diskBaseline              map[string]prevDisk                                   // Latest disk I/O counters of any interval, seeds a new interval
	diskUsageCacheDuration    time.Duration                                         // How long to cache disk usage (to avoid waking sleeping disks)
	lastDiskUsageUpdate       time.Time                                             // Last time disk usage was collected
	netInterfaces             map[string]bool                                       // Valid network interfaces; true if byte counters come from MAC stats (Jetson nvethernet)
	netIoStats                map[uint16]system.NetIoStats                          // Keeps track of bandwidth usage per cache interval
	netInterfaceDeltaTrackers map[uint16]*deltatracker.DeltaTracker[string, uint64] // Per-cache-time NIC delta trackers
	dockerManager             *dockerManager                                        // Manages Docker API requests
	sensorConfig              *SensorConfig                                         // Sensors config
	tempsReading              atomic.Bool                                           // A temperature read is still running (possibly blocked in the kernel)
	fansReading               atomic.Bool                                           // A fan read is still running (possibly blocked in the kernel)
	systemInfo                system.Info                                           // Host system info (dynamic)
	systemDetails             system.Details                                        // Host system details (static, once-per-connection)
	detailsDirty              bool                                                  // Whether system details have changed and need to be resent
	gpuManager                *GPUManager                                           // Manages GPU data
	cache                     *systemDataCache                                      // Cache for system stats based on cache time
	handlerRegistry           *HandlerRegistry                                      // Registry for routing incoming messages
	server                    *ssh.Server                                           // SSH server
	serverListener            net.Listener                                          // SSH listener, also closed if Serve has not started yet
	serverMu                  sync.Mutex                                            // Guards server and serverListener
	dataDir                   string                                                // Directory for persisting data
	smartManager              *SmartManager                                         // Manages SMART data
	systemdManager            *systemdManager                                       // Manages systemd services
	storagePoolManager        *StoragePoolManager                                   // Manages storage pool and dataset data
	packageUpdates            *packageUpdatesManager                                // Checks for pending package updates
}

// NewAgent creates a new agent with the given data directory for persisting data.
// If the data directory is not set, it will attempt to find the optimal directory.
func NewAgent(dataDir ...string) (agent *Agent, err error) {
	agent = &Agent{
		fsStats: make(map[string]*system.FsStats),
		cache:   NewSystemDataCache(),
	}

	// Initialize disk I/O previous counters storage
	agent.diskPrev = make(map[uint16]map[string]prevDisk)
	// Initialize per-cache-time network tracking structures
	agent.netIoStats = make(map[uint16]system.NetIoStats)
	agent.netInterfaceDeltaTrackers = make(map[uint16]*deltatracker.DeltaTracker[string, uint64])

	agent.dataDir, err = GetDataDir(dataDir...)
	if err != nil {
		slog.Warn("Data directory not found")
	} else {
		slog.Info("Data directory", "path", agent.dataDir)
	}

	agent.memCalc, _ = utils.GetEnv("MEM_CALC")

	if useCgroup, exists := utils.GetEnv("USE_CGROUP"); exists {
		agent.forceUseCgroup = useCgroup == "true"
	}
	agent.initializeCpu()
	agent.sensorConfig = agent.newSensorConfig()

	// Parse disk usage cache duration (e.g., "15m", "1h") to avoid waking sleeping disks
	if diskUsageCache, exists := utils.GetEnv("DISK_USAGE_CACHE"); exists {
		if duration, err := time.ParseDuration(diskUsageCache); err == nil {
			agent.diskUsageCacheDuration = duration
			slog.Info("DISK_USAGE_CACHE", "duration", duration)
		} else {
			slog.Warn("Invalid DISK_USAGE_CACHE", "err", err)
		}
	}

	// Set up slog with a log level determined by the LOG_LEVEL env var
	if logLevelStr, exists := utils.GetEnv("LOG_LEVEL"); exists {
		switch strings.ToLower(logLevelStr) {
		case "debug":
			agent.debug = true
			slog.SetLogLoggerLevel(slog.LevelDebug)
		case "warn":
			slog.SetLogLoggerLevel(slog.LevelWarn)
		case "error":
			slog.SetLogLoggerLevel(slog.LevelError)
		}
	}

	slog.Debug(beszel.AppName, "version", beszel.Version, "protocol", beszel.ProtocolVersion)

	agent.warnIfRootCgroup()

	// initialize docker manager
	agent.dockerManager = newDockerManager(agent)

	// initialize system info
	agent.refreshSystemDetails()

	// SMART_INTERVAL env var to update smart data at this interval
	if smartIntervalEnv, exists := utils.GetEnv("SMART_INTERVAL"); exists {
		if duration, err := time.ParseDuration(smartIntervalEnv); err == nil && duration > 0 {
			agent.systemDetails.SmartInterval = duration
			slog.Info("SMART_INTERVAL", "duration", duration)
		} else {
			slog.Warn("Invalid SMART_INTERVAL", "err", err)
		}
	}

	// initialize handler registry
	agent.handlerRegistry = NewHandlerRegistry()

	agent.storagePoolManager = newStoragePoolManager()

	// Retain ZFS_INTERVAL for the shared storage pool detail refresh interval.
	if zfsIntervalEnv, exists := utils.GetEnv("ZFS_INTERVAL"); exists {
		if duration, err := time.ParseDuration(zfsIntervalEnv); err == nil && duration > 0 {
			agent.storagePoolManager.detailInterval = duration
			agent.systemDetails.ZfsInterval = duration
			slog.Info("ZFS_INTERVAL", "duration", duration)
		} else {
			slog.Warn("Invalid ZFS_INTERVAL", "err", err)
		}
	}

	// initialize disk info
	agent.initializeDiskInfo()

	// initialize net io stats
	agent.initializeNetIoStats()

	agent.systemdManager, err = newSystemdManager()
	if err != nil {
		slog.Debug("Systemd", "err", err)
	}
	if agent.systemdManager != nil {
		agent.systemInfo.SystemdLogs = agent.systemdManager.logsEnabled
	}

	agent.smartManager, err = NewSmartManager()
	if err != nil {
		slog.Debug("SMART", "err", err)
	}

	agent.packageUpdates = newPackageUpdatesManager(agent.dataDir)

	// initialize GPU manager
	agent.gpuManager, err = NewGPUManager()
	if err != nil {
		slog.Debug("GPU", "err", err)
	}

	// if debugging, print stats
	if agent.debug {
		slog.Debug("Stats", "data", agent.gatherStats(common.DataRequestOptions{CacheTimeMs: defaultDataCacheTimeMs, IncludeDetails: true}))
	}

	return agent, nil
}

func (a *Agent) gatherStats(options common.DataRequestOptions) *system.CombinedData {
	a.Lock()
	defer a.Unlock()

	cacheTimeMs := options.CacheTimeMs
	data, isCached := a.cache.Get(cacheTimeMs)
	if isCached {
		slog.Debug("Cached data", "cacheTimeMs", cacheTimeMs)
		return data
	}

	*data = system.CombinedData{
		Stats: a.getSystemStats(cacheTimeMs),
		Info:  a.systemInfo,
	}

	// slog.Info("System data", "data", data, "cacheTimeMs", cacheTimeMs)

	if a.dockerManager != nil {
		if containerStats, err := a.dockerManager.getDockerStats(cacheTimeMs); err == nil {
			data.Containers = containerStats
			slog.Debug("Containers", "data", data.Containers)
		} else {
			slog.Debug("Containers", "err", err)
		}
	}

	// skip updating systemd services if cache time is not the default 60sec interval
	if a.systemdManager != nil && cacheTimeMs == defaultDataCacheTimeMs {
		totalCount := uint16(a.systemdManager.getServiceStatsCount())
		if totalCount > 0 {
			numFailed := a.systemdManager.getFailedServiceCount()
			data.Info.Services = []uint16{totalCount, numFailed}
		}
		if a.systemdManager.hasFreshStats {
			data.SystemdServices = a.systemdManager.getServiceStats(nil, false)
			data.SystemdServicesUpdated = true
			// Preserve an explicit zero count so the hub can distinguish a fresh
			// empty snapshot from a response that omitted systemd data.
			if totalCount == 0 {
				data.Info.Services = []uint16{0, 0}
			}
		}
	}

	if a.packageUpdates != nil {
		data.Info.PackageUpdates = a.packageUpdates.get(time.Now())
	}

	data.Stats.ExtraFs = make(map[string]*system.FsStats)
	data.Info.ExtraFsPct = make(map[string]float64)
	for name, stats := range a.fsStats {
		if stats.Root {
			if stats.Name != "" {
				data.Info.RootDiskName = stats.Name
			}
			continue
		}
		if stats.DiskTotal > 0 {
			// Use custom name if available, otherwise use device name
			key := name
			if stats.Name != "" {
				key = stats.Name
			}
			data.Stats.ExtraFs[key] = stats
			// Add percentages to Info struct for dashboard
			if stats.DiskTotal > 0 {
				pct := utils.TwoDecimals((stats.DiskUsed / stats.DiskTotal) * 100)
				data.Info.ExtraFsPct[key] = pct
			}
		}
	}
	slog.Debug("Extra FS", "data", data.Stats.ExtraFs)

	a.cache.Set(data, cacheTimeMs)

	return a.attachSystemDetails(data, cacheTimeMs, options.IncludeDetails)
}

// Start serves requests over SSH until ctx is cancelled or the process
// receives SIGINT or SIGTERM. It refreshes the health file every
// healthRefreshInterval while the SSH server listens and removes it on exit.
// It returns an error if the server cannot listen or stops on its own.
func (a *Agent) Start(ctx context.Context, serverOptions ServerOptions) error {
	if ignored := ignoredSettings(); len(ignored) > 0 {
		slog.Warn("Ignoring settings: this agent has no hub client and always serves SSH", "settings", strings.Join(ignored, ","))
	}

	sigCtx, stopSignals := signal.NotifyContext(ctx, syscall.SIGINT, syscall.SIGTERM)
	defer stopSignals()

	server, listener, err := a.prepareSSHServer(serverOptions)
	if err != nil {
		a.cleanupSensorShadow()
		return err
	}
	served := make(chan error, 1)
	go func() { served <- a.serveSSHServer(server, listener) }()

	_ = health.Update()
	healthTicker := time.NewTicker(healthRefreshInterval)
	defer healthTicker.Stop()

	for {
		select {
		case <-healthTicker.C:
			_ = health.Update()
		case err := <-served:
			a.cleanupSensorShadow()
			cleanupErr := health.CleanUp()
			// StopServer closes the listener, then the server: Serve reports
			// either, and both mean a deliberate stop.
			if errors.Is(err, ssh.ErrServerClosed) || errors.Is(err, net.ErrClosed) {
				return cleanupErr
			}
			return fmt.Errorf("SSH server stopped: %w", err)
		case <-sigCtx.Done():
			slog.Info("Shutting down", "cause", context.Cause(sigCtx))
			_ = a.StopServer()
			<-served
			a.cleanupSensorShadow()
			return health.CleanUp()
		}
	}
}

// ignoredSettings lists the set settings that have no effect: the hub client
// settings, since the agent has no hub client, and DISABLE_SSH, since SSH is
// the only way the agent is reached.
func ignoredSettings() []string {
	var set []string
	for _, name := range []string{"HUB_URL", "TOKEN", "DISABLE_SSH"} {
		if value, _ := utils.GetEnv(name); value != "" {
			set = append(set, name)
		}
	}
	return set
}
