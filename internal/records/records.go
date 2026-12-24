// Package records handles creating longer records and deleting old records.
package records

import (
	"cmp"
	"encoding/json"
	"math"
	"math/bits"
	"slices"
	"time"

	"github.com/henrygd/beszel/internal/entities/container"
	"github.com/henrygd/beszel/internal/entities/monitor"
	"github.com/henrygd/beszel/internal/entities/proxmox"
	"github.com/henrygd/beszel/internal/entities/system"

	"ganigeorgiev.com/pocketbase/dbx"
	"ganigeorgiev.com/pocketbase/pocketbase/core"
	"ganigeorgiev.com/pocketbase/pocketbase/tools/types"
)

type RecordManager struct {
	app core.App
}

type LongerRecordData struct {
	shorterType        string
	longerType         string
	longerTimeDuration time.Duration
	minShorterRecords  int
}

// shorterRecordCutoff returns the time after which shorter records are included in a longer record.
//
// 1m records are samples created independently of this job, so the window is the full longer period.
// Other types are created by this job, a few ms after it starts. The record created one full period
// ago covers the previous period but lands right on the window boundary. Records created by this job
// are always a multiple of the job interval (10 minutes) apart, so moving the cutoff forward by half
// that interval excludes it without ever landing on another record.
func (d *LongerRecordData) shorterRecordCutoff(now time.Time) time.Time {
	cutoff := now.Add(d.longerTimeDuration)
	if d.shorterType != "1m" {
		cutoff = cutoff.Add(5 * time.Minute)
	}
	return cutoff
}

type RecordIds []struct {
	Id string `db:"id"`
}

func NewRecordManager(app core.App) *RecordManager {
	return &RecordManager{app}
}

// StatsRecord holds the raw stats blob of a shorter record.
type StatsRecord struct {
	Stats []byte `db:"stats"`
}

// Create longer records by averaging shorter records
func (rm *RecordManager) CreateLongerRecords() {
	now := time.Now().UTC()
	longerRecordData := []LongerRecordData{
		{
			shorterType: "1m",
			// change to 9 from 10 to allow edge case timing or short pauses
			minShorterRecords:  9,
			longerType:         "10m",
			longerTimeDuration: -10 * time.Minute,
		},
		{
			shorterType:        "10m",
			minShorterRecords:  2,
			longerType:         "20m",
			longerTimeDuration: -20 * time.Minute,
		},
		{
			shorterType:        "20m",
			minShorterRecords:  6,
			longerType:         "120m",
			longerTimeDuration: -120 * time.Minute,
		},
		{
			shorterType:        "120m",
			minShorterRecords:  4,
			longerType:         "480m",
			longerTimeDuration: -480 * time.Minute,
		},
	}
	// wrap the operations in a transaction
	// Pocketbase cron does not handle errors, log them here.
	err := rm.app.RunInTransaction(func(txApp core.App) error {
		var err error

		collections := [3]*core.Collection{}
		for i, name := range [3]string{"system_stats", "container_stats", "pve_stats"} {
			collections[i], err = txApp.FindCachedCollectionByNameOrId(name)
			if err != nil {
				return err
			}
		}
		monitorStatsColl, err := txApp.FindCachedCollectionByNameOrId("network_monitor_stats")
		if err != nil {
			return err
		}
		var systems RecordIds
		db := txApp.DB()

		if err := db.NewQuery("SELECT id FROM systems WHERE status='up'").All(&systems); err != nil {
			return err
		}

		// loop through all active systems, time periods, and collections
		for _, system := range systems {
			// log.Println("processing system", system.GetString("name"))
			for i := range longerRecordData {
				recordData := longerRecordData[i]
				// log.Println("processing longer record type", recordData.longerType)
				// add one minute padding for longer records because they are created slightly later than the job start time
				longerRecordPeriod := now.Add(recordData.longerTimeDuration + time.Minute)
				shorterRecordPeriod := recordData.shorterRecordCutoff(now)
				for _, collection := range collections {
					// check creation time of last longer record if not 10m, since 10m is created every run
					if recordData.longerType != "10m" {
						count, err := txApp.CountRecords(collection.Id, dbx.NewExp(
							"system = {:system} AND type = {:type} AND created > {:created}",
							dbx.Params{
								"type":    recordData.longerType,
								"system":  system.Id,
								"created": longerRecordPeriod.Format(types.DefaultDateLayout),
							},
						))
						if err != nil {
							return err
						}
						// continue if longer record exists
						if count > 0 {
							continue
						}
					}
					// get shorter records from the past x minutes, oldest first
					// since averaging keeps the last value of some fields
					var shorterRecords []StatsRecord

					params := dbx.Params{
						"type":    recordData.shorterType,
						"system":  system.Id,
						"created": shorterRecordPeriod.Format(types.DefaultDateLayout),
					}

					err := db.
						Select("stats").
						From(collection.Name).
						Where(dbx.NewExp(
							"system={:system} AND type={:type} AND created > {:created}",
							params,
						)).
						OrderBy("created").
						All(&shorterRecords)
					if err != nil {
						rm.app.Logger().Error("failed to fetch shorter records", "collection", collection.Name, "system", system.Id, "err", err)
						continue
					}

					// continue if not enough shorter records
					if len(shorterRecords) < recordData.minShorterRecords {
						continue
					}
					// average the shorter records and create longer record
					longerRecord := core.NewRecord(collection)
					longerRecord.Set("system", system.Id)
					longerRecord.Set("type", recordData.longerType)
					switch collection.Name {
					case "system_stats":
						longerRecord.Set("stats", AverageSystemStats(shorterRecords))
					case "container_stats":
						longerRecord.Set("stats", AverageContainerStats(shorterRecords))
					case "pve_stats":
						longerRecord.Set("stats", AverageProxmoxStats(shorterRecords))
					}
					if err := txApp.SaveNoValidate(longerRecord); err != nil {
						txApp.Logger().Error("failed to save longer record", "err", err)
					}
				}
			}
		}

		// network_monitor_stats is aggregated per monitor (not per system)
		var monitors []struct {
			Id     string `db:"id"`
			System string `db:"system"`
		}
		// Disabled monitors still have history that must advance through retention tiers.
		if err := db.NewQuery("SELECT id, system FROM network_monitors").All(&monitors); err != nil {
			return err
		}

		for _, monitorRec := range monitors {
			for i := range longerRecordData {
				recordData := longerRecordData[i]
				longerRecordPeriod := now.Add(recordData.longerTimeDuration + time.Minute)
				shorterRecordPeriod := recordData.shorterRecordCutoff(now)

				if recordData.longerType != "10m" {
					count, err := txApp.CountRecords(monitorStatsColl.Id, dbx.NewExp(
						"monitor={:monitor} AND type={:type} AND created>{:created}",
						dbx.Params{
							"monitor": monitorRec.Id,
							"type":    recordData.longerType,
							"created": longerRecordPeriod.UnixMilli(),
						},
					))
					if err != nil {
						return err
					}
					if count > 0 {
						continue
					}
				}

				stats, count, err := rm.AverageMonitorStats(db, monitorRec.Id, recordData.shorterType, shorterRecordPeriod.UnixMilli())
				if err != nil {
					txApp.Logger().Error("failed to average monitor stats", "monitor", monitorRec.Id, "err", err)
					continue
				}
				// Monitor intervals can exceed the aggregation window, so average
				// any available records at every level and skip only empty windows.
				if count == 0 {
					continue
				}

				longerRecord := core.NewRecord(monitorStatsColl)
				longerRecord.Set("system", monitorRec.System)
				longerRecord.Set("monitor", monitorRec.Id)
				longerRecord.Set("type", recordData.longerType)
				longerRecord.Set("created", now.UnixMilli())
				longerRecord.Set("res_min", stats.ResMin)
				longerRecord.Set("res_max", stats.ResMax)
				longerRecord.Set("total_count", stats.TotalCount)
				longerRecord.Set("success_count", stats.SuccessCount)
				longerRecord.Set("res_sum", stats.ResponseSum)
				if err := txApp.SaveNoValidate(longerRecord); err != nil {
					txApp.Logger().Error("failed to save monitor longer record", "err", err)
				}
			}
		}

		return nil
	})
	if err != nil {
		rm.app.Logger().Error("failed to create longer records", "err", err)
	}
}

func getCreatedTimeField(collectionName string, period time.Time) any {
	// network_monitor_stats stores created as unix timestamp in ms, not as a date string
	if collectionName == "network_monitor_stats" {
		return period.UnixMilli()
	}
	return period.Format(types.DefaultDateLayout)
}

// AverageSystemStats calculates the average stats of system_stats records.
// Records must be in creation order: some fields keep the value of the last record.
func AverageSystemStats(records []StatsRecord) system.Stats {
	stats := make([]system.Stats, 0, len(records))
	for _, record := range records {
		var s system.Stats
		if err := json.Unmarshal(record.Stats, &s); err != nil {
			continue
		}
		stats = append(stats, s)
	}
	return AverageSystemStatsSlice(stats)
}

// AverageSystemStatsSlice computes the average of a slice of system stats.
func AverageSystemStatsSlice(records []system.Stats) system.Stats {
	var sum system.Stats
	count := float64(len(records))
	if count == 0 {
		return sum
	}

	wifiSums := make(map[string]int)
	wifiCounts := make(map[string]int)
	// necessary because uint8 is not big enough for the sum
	batterySum := 0
	batteryCount := 0
	batterySums := make(map[string]uint64)
	batteryCounts := make(map[string]uint64)
	// accumulate per-core usage across records
	var cpuCoresSums []uint64
	// accumulate cpu breakdown [user, system, iowait, steal, idle]
	var cpuBreakdownSums []float64
	// per-sensor sample counts, so a sensor missing from some samples is not averaged as zero
	tempCounts := make(map[string]float64)
	var fanSums map[string]uint64
	fanCounts := make(map[string]uint64)
	// inode data is missing from older agents and some filesystems, so count only records that have it
	inodeCount := 0.0
	fsInodeCounts := make(map[string]float64)
	zfsPoolCounts := make(map[string]uint64)
	zfsCapacityCounts := make(map[string]uint64)
	// swap I/O is averaged over the records that have it, and stays nil if none do
	var swapIOSum [2]uint64
	swapIOCount := uint64(0)
	// uint32 could overflow when summing many records
	var tcpSums [3]uint64
	tcpCount := uint64(0)

	// Accumulate totals
	for i := range records {
		stats := &records[i]
		for id, signal := range stats.WiFi {
			wifiSums[id] += int(signal)
			wifiCounts[id]++
		}

		sum.Cpu += stats.Cpu
		// accumulate cpu time breakdowns if present
		if stats.CpuBreakdown != nil {
			if len(cpuBreakdownSums) < len(stats.CpuBreakdown) {
				cpuBreakdownSums = append(cpuBreakdownSums, make([]float64, len(stats.CpuBreakdown)-len(cpuBreakdownSums))...)
			}
			for j, v := range stats.CpuBreakdown {
				cpuBreakdownSums[j] += v
			}
		}
		memBytes, swapBytes, maxMemBytes := memoryBytes(stats)
		for j, v := range memBytes {
			sum.MemBytes[j] += v
		}
		sum.SwapBytes[0] += swapBytes[0]
		sum.SwapBytes[1] += swapBytes[1]
		sum.MemPct += stats.MemPct
		if v := stats.SwapIO; v != nil {
			swapIOSum[0] += v[0]
			swapIOSum[1] += v[1]
			swapIOCount++
		}
		sum.DiskTotal += stats.DiskTotal
		sum.DiskUsed += stats.DiskUsed
		sum.DiskPct += stats.DiskPct
		if stats.InodesTotal > 0 {
			sum.InodesTotal += stats.InodesTotal
			sum.InodesUsed += stats.InodesUsed
			inodeCount++
		}
		sum.NetworkSent += stats.NetworkSent
		sum.NetworkRecv += stats.NetworkRecv
		sum.LoadAvg[0] += stats.LoadAvg[0]
		sum.LoadAvg[1] += stats.LoadAvg[1]
		sum.LoadAvg[2] += stats.LoadAvg[2]
		sum.Bandwidth[0] += stats.Bandwidth[0]
		sum.Bandwidth[1] += stats.Bandwidth[1]
		sum.DiskIO[0] += stats.DiskIO[0]
		sum.DiskIO[1] += stats.DiskIO[1]
		for i := range stats.DiskIoStats {
			sum.DiskIoStats[i] += stats.DiskIoStats[i]
		}
		// older and non-Linux agents omit tcp connections, so don't average them in as zero
		if stats.TcpConnections != [3]uint32{} {
			for i, v := range stats.TcpConnections {
				tcpSums[i] += uint64(v)
			}
			tcpCount++
		}
		if hasBattery(stats.Battery, stats.Batteries) {
			batterySum += int(stats.Battery[0])
			batteryCount++
			sum.Battery[1] = stats.Battery[1]
		}
		for name, percent := range stats.Batteries {
			batterySums[name] += uint64(percent)
			batteryCounts[name]++
		}

		// accumulate per-core usage if present
		if stats.CpuCoresUsage != nil {
			if len(cpuCoresSums) < len(stats.CpuCoresUsage) {
				// extend slices to accommodate core count
				cpuCoresSums = append(cpuCoresSums, make([]uint64, len(stats.CpuCoresUsage)-len(cpuCoresSums))...)
			}
			for j, v := range stats.CpuCoresUsage {
				cpuCoresSums[j] += uint64(v)
			}
		}
		// Set peak values
		sum.MaxCpu = max(sum.MaxCpu, stats.MaxCpu, stats.Cpu)
		sum.MaxMemBytes = max(sum.MaxMemBytes, maxMemBytes, memBytes[1])
		sum.MaxNetworkSent = max(sum.MaxNetworkSent, stats.MaxNetworkSent, stats.NetworkSent)
		sum.MaxNetworkRecv = max(sum.MaxNetworkRecv, stats.MaxNetworkRecv, stats.NetworkRecv)
		sum.MaxBandwidth[0] = max(sum.MaxBandwidth[0], stats.MaxBandwidth[0], stats.Bandwidth[0])
		sum.MaxBandwidth[1] = max(sum.MaxBandwidth[1], stats.MaxBandwidth[1], stats.Bandwidth[1])
		sum.MaxDiskIO[0] = max(sum.MaxDiskIO[0], stats.MaxDiskIO[0], stats.DiskIO[0])
		sum.MaxDiskIO[1] = max(sum.MaxDiskIO[1], stats.MaxDiskIO[1], stats.DiskIO[1])
		sum.DiskIOTotal[0] = max(sum.DiskIOTotal[0], stats.DiskIOTotal[0])
		sum.DiskIOTotal[1] = max(sum.DiskIOTotal[1], stats.DiskIOTotal[1])
		for i := range stats.DiskIoStats {
			sum.MaxDiskIoStats[i] = max(sum.MaxDiskIoStats[i], stats.MaxDiskIoStats[i], stats.DiskIoStats[i])
		}

		// Accumulate network interfaces
		if sum.NetworkInterfaces == nil {
			sum.NetworkInterfaces = make(map[string][4]uint64, len(stats.NetworkInterfaces))
		}
		for key, value := range stats.NetworkInterfaces {
			sum.NetworkInterfaces[key] = [4]uint64{
				sum.NetworkInterfaces[key][0] + value[0],
				sum.NetworkInterfaces[key][1] + value[1],
				max(sum.NetworkInterfaces[key][2], value[2]),
				max(sum.NetworkInterfaces[key][3], value[3]),
			}
		}

		// Sum network interface errors and discards. These are event counts, so they are not averaged.
		if len(stats.NetworkInterfaceErrors) > 0 && sum.NetworkInterfaceErrors == nil {
			sum.NetworkInterfaceErrors = make(map[string][4]uint64, len(stats.NetworkInterfaceErrors))
		}
		for key, value := range stats.NetworkInterfaceErrors {
			counts := sum.NetworkInterfaceErrors[key]
			for i := range counts {
				counts[i] += value[i]
			}
			sum.NetworkInterfaceErrors[key] = counts
		}

		// Accumulate temperatures
		if stats.Temperatures != nil {
			if sum.Temperatures == nil {
				sum.Temperatures = make(map[string]float64, len(stats.Temperatures))
			}
			for key, value := range stats.Temperatures {
				sum.Temperatures[key] += value
				tempCounts[key]++
			}
		}

		// Accumulate fan speeds
		if stats.Fans != nil {
			if fanSums == nil {
				fanSums = make(map[string]uint64, len(stats.Fans))
			}
			for key, value := range stats.Fans {
				fanSums[key] += uint64(value)
				fanCounts[key]++
			}
		}

		// Accumulate extra filesystem stats
		if stats.ExtraFs != nil {
			if sum.ExtraFs == nil {
				sum.ExtraFs = make(map[string]*system.FsStats, len(stats.ExtraFs))
			}
			for key, value := range stats.ExtraFs {
				if value == nil {
					continue
				}
				if _, ok := sum.ExtraFs[key]; !ok {
					sum.ExtraFs[key] = &system.FsStats{}
				}
				fs := sum.ExtraFs[key]
				fs.DiskTotal += value.DiskTotal
				fs.DiskUsed += value.DiskUsed
				if value.InodesTotal > 0 {
					fs.InodesTotal += value.InodesTotal
					fs.InodesUsed += value.InodesUsed
					fsInodeCounts[key]++
				}
				fs.DiskReadBytes += value.DiskReadBytes
				fs.DiskWriteBytes += value.DiskWriteBytes
				fs.MaxDiskReadBytes = max(fs.MaxDiskReadBytes, value.MaxDiskReadBytes, value.DiskReadBytes)
				fs.MaxDiskWriteBytes = max(fs.MaxDiskWriteBytes, value.MaxDiskWriteBytes, value.DiskWriteBytes)
				fs.TotalRead = max(fs.TotalRead, value.TotalRead)
				fs.TotalWrite = max(fs.TotalWrite, value.TotalWrite)
				for i := range value.DiskIoStats {
					fs.DiskIoStats[i] += value.DiskIoStats[i]
					fs.MaxDiskIoStats[i] = max(fs.MaxDiskIoStats[i], value.MaxDiskIoStats[i], value.DiskIoStats[i])
				}
			}
		}

		// Accumulate ZFS pool stats. Counts are tracked per entry so a pool
		// missing from some samples is not averaged as zero.
		if stats.ZfsPools != nil {
			if sum.ZfsPools == nil {
				sum.ZfsPools = make(map[string]*system.ZfsPool, len(stats.ZfsPools))
			}
			for name, value := range stats.ZfsPools {
				if value == nil {
					continue
				}
				pool := sum.ZfsPools[name]
				if pool == nil {
					pool = &system.ZfsPool{HideUsage: value.HideUsage, HideIO: value.HideIO}
					sum.ZfsPools[name] = pool
				}
				// Never average physical and usable capacity into the same value.
				if pool.Raw != value.Raw {
					pool.Total, pool.Used = 0, 0
					zfsCapacityCounts[name] = 0
				}
				pool.HideUsage = pool.HideUsage && value.HideUsage
				pool.HideIO = pool.HideIO && value.HideIO
				pool.DisplayName = value.DisplayName
				pool.Raw = value.Raw
				zfsCapacityCounts[name]++
				pool.Total += value.Total
				pool.Used += value.Used
				pool.ReadBytes += value.ReadBytes
				pool.WriteBytes += value.WriteBytes
				if value.Health != "" {
					pool.Health = value.Health
				}
				zfsPoolCounts[name]++
			}
		}
		// Accumulate GPU data
		if stats.GPUData != nil {
			if sum.GPUData == nil {
				sum.GPUData = make(map[string]system.GPUData, len(stats.GPUData))
			}
			for id, value := range stats.GPUData {
				gpu, ok := sum.GPUData[id]
				if !ok {
					gpu = system.GPUData{Name: value.Name}
				}
				gpu.Temperature += value.Temperature
				gpu.MemoryUsed += value.MemoryUsed
				gpu.MemoryTotal += value.MemoryTotal
				gpu.Usage += value.Usage
				gpu.Power += value.Power
				gpu.PowerPkg += value.PowerPkg
				gpu.Count += value.Count

				if value.Engines != nil {
					if gpu.Engines == nil {
						gpu.Engines = make(map[string]float64, len(value.Engines))
					}
					for engineKey, engineValue := range value.Engines {
						gpu.Engines[engineKey] += engineValue
					}
				}

				sum.GPUData[id] = gpu
			}
		}
	}

	// Compute averages
	sum.Cpu = twoDecimals(sum.Cpu / count)
	for i := range sum.MemBytes {
		sum.MemBytes[i] = sum.MemBytes[i] / uint64(count)
	}
	sum.MemPct = twoDecimals(sum.MemPct / count)
	sum.SwapBytes[0] = sum.SwapBytes[0] / uint64(count)
	sum.SwapBytes[1] = sum.SwapBytes[1] / uint64(count)
	// TODO: stop populating deprecated GB fields when they are removed from the agent
	sum.Mem = bytesToGigabytes(sum.MemBytes[0])
	sum.MemUsed = bytesToGigabytes(sum.MemBytes[1])
	sum.MemBuffCache = bytesToGigabytes(sum.MemBytes[2])
	sum.MemZfsArc = bytesToGigabytes(sum.MemBytes[3])
	sum.MaxMem = bytesToGigabytes(sum.MaxMemBytes)
	sum.Swap = bytesToGigabytes(sum.SwapBytes[0])
	sum.SwapUsed = bytesToGigabytes(sum.SwapBytes[1])
	if swapIOCount > 0 {
		sum.SwapIO = &[2]uint64{swapIOSum[0] / swapIOCount, swapIOSum[1] / swapIOCount}
	}
	sum.DiskTotal = twoDecimals(sum.DiskTotal / count)
	sum.DiskUsed = twoDecimals(sum.DiskUsed / count)
	sum.DiskPct = twoDecimals(sum.DiskPct / count)
	if inodeCount > 0 {
		sum.InodesTotal = twoDecimals(sum.InodesTotal / inodeCount)
		sum.InodesUsed = twoDecimals(sum.InodesUsed / inodeCount)
	}
	sum.DiskIO[0] = sum.DiskIO[0] / uint64(count)
	sum.DiskIO[1] = sum.DiskIO[1] / uint64(count)
	for i := range sum.DiskIoStats {
		sum.DiskIoStats[i] = twoDecimals(sum.DiskIoStats[i] / count)
	}
	sum.NetworkSent = twoDecimals(sum.NetworkSent / count)
	sum.NetworkRecv = twoDecimals(sum.NetworkRecv / count)
	sum.LoadAvg[0] = twoDecimals(sum.LoadAvg[0] / count)
	sum.LoadAvg[1] = twoDecimals(sum.LoadAvg[1] / count)
	sum.LoadAvg[2] = twoDecimals(sum.LoadAvg[2] / count)
	sum.Bandwidth[0] = sum.Bandwidth[0] / uint64(count)
	sum.Bandwidth[1] = sum.Bandwidth[1] / uint64(count)
	if tcpCount > 0 {
		for i := range tcpSums {
			sum.TcpConnections[i] = uint32(math.Round(float64(tcpSums[i]) / float64(tcpCount)))
		}
	}
	if batteryCount > 0 {
		sum.Battery[0] = uint8(batterySum / batteryCount)
	}
	if len(batterySums) > 0 {
		sum.Batteries = make(map[string]uint8, len(batterySums))
		for name, total := range batterySums {
			sum.Batteries[name] = uint8(total / batteryCounts[name])
		}
	}

	// Average network interfaces
	if sum.NetworkInterfaces != nil {
		for key := range sum.NetworkInterfaces {
			sum.NetworkInterfaces[key] = [4]uint64{
				sum.NetworkInterfaces[key][0] / uint64(count),
				sum.NetworkInterfaces[key][1] / uint64(count),
				sum.NetworkInterfaces[key][2],
				sum.NetworkInterfaces[key][3],
			}
		}
	}

	// Average temperatures
	for key := range sum.Temperatures {
		sum.Temperatures[key] = twoDecimals(sum.Temperatures[key] / tempCounts[key])
	}

	// Average fan speeds
	if fanSums != nil {
		sum.Fans = make(map[string]uint16, len(fanSums))
		for key, value := range fanSums {
			sum.Fans[key] = uint16(value / fanCounts[key])
		}
	}

	// Average extra filesystem stats
	if sum.ExtraFs != nil {
		for key := range sum.ExtraFs {
			fs := sum.ExtraFs[key]
			fs.DiskTotal = twoDecimals(fs.DiskTotal / count)
			fs.DiskUsed = twoDecimals(fs.DiskUsed / count)
			if inodeCount := fsInodeCounts[key]; inodeCount > 0 {
				fs.InodesTotal = twoDecimals(fs.InodesTotal / inodeCount)
				fs.InodesUsed = twoDecimals(fs.InodesUsed / inodeCount)
			}
			fs.DiskReadBytes = fs.DiskReadBytes / uint64(count)
			fs.DiskWriteBytes = fs.DiskWriteBytes / uint64(count)
			for i := range fs.DiskIoStats {
				fs.DiskIoStats[i] = twoDecimals(fs.DiskIoStats[i] / count)
			}
		}
	}

	// Average ZFS pool stats.
	for name, pool := range sum.ZfsPools {
		entryCount := zfsPoolCounts[name]
		pool.Total = twoDecimals(pool.Total / float64(zfsCapacityCounts[name]))
		pool.Used = twoDecimals(pool.Used / float64(zfsCapacityCounts[name]))
		pool.ReadBytes /= entryCount
		pool.WriteBytes /= entryCount
	}
	// Average GPU data
	if sum.GPUData != nil {
		for id := range sum.GPUData {
			gpu := sum.GPUData[id]
			gpu.Temperature = twoDecimals(gpu.Temperature / count)
			gpu.MemoryUsed = twoDecimals(gpu.MemoryUsed / count)
			gpu.MemoryTotal = twoDecimals(gpu.MemoryTotal / count)
			gpu.Usage = twoDecimals(gpu.Usage / count)
			gpu.Power = twoDecimals(gpu.Power / count)
			gpu.PowerPkg = twoDecimals(gpu.PowerPkg / count)
			gpu.Count = twoDecimals(gpu.Count / count)

			if gpu.Engines != nil {
				for engineKey := range gpu.Engines {
					gpu.Engines[engineKey] = twoDecimals(gpu.Engines[engineKey] / count)
				}
			}

			sum.GPUData[id] = gpu
		}
	}

	// Average per-core usage
	if len(cpuCoresSums) > 0 {
		avg := make(system.Uint8Slice, len(cpuCoresSums))
		for i := range cpuCoresSums {
			v := math.Round(float64(cpuCoresSums[i]) / count)
			avg[i] = uint8(v)
		}
		sum.CpuCoresUsage = avg
	}

	// Average CPU breakdown
	if len(cpuBreakdownSums) > 0 {
		avg := make([]float64, len(cpuBreakdownSums))
		for i := range cpuBreakdownSums {
			avg[i] = twoDecimals(cpuBreakdownSums[i] / count)
		}
		sum.CpuBreakdown = avg
	}

	// RSSI averages exclude records where the interface was absent.
	if len(wifiSums) > 0 {
		sum.WiFi = make(map[string]int8, len(wifiSums))
		for id, total := range wifiSums {
			sum.WiFi[id] = int8(math.Round(float64(total) / float64(wifiCounts[id])))
		}
	}

	return sum
}

func hasBattery(legacy [2]uint8, batteries map[string]uint8) bool {
	return legacy != [2]uint8{} || len(batteries) > 0
}

// AverageContainerStats calculates the average stats of container_stats records.
// Records must be in creation order, matching the averaging of system stats.
func AverageContainerStats(records []StatsRecord) []container.Stats {
	allStats := make([][]container.Stats, 0, len(records))
	for _, record := range records {
		var cs []container.Stats
		if err := json.Unmarshal(record.Stats, &cs); err != nil {
			return []container.Stats{}
		}
		allStats = append(allStats, cs)
	}
	return AverageContainerStatsSlice(allStats)
}

// AverageContainerStatsSlice computes the average of container stats across multiple time periods.
func AverageContainerStatsSlice(records [][]container.Stats) []container.Stats {
	if len(records) == 0 {
		return []container.Stats{}
	}
	sums := make(map[string]*container.Stats)
	diskIOAverages := make(map[string]*diskIOAverage)
	count := float64(len(records))

	for _, containerStats := range records {
		for i := range containerStats {
			stat := &containerStats[i]
			if _, ok := sums[stat.Name]; !ok {
				sums[stat.Name] = &container.Stats{Name: stat.Name}
			}
			sums[stat.Name].Cpu += stat.Cpu
			sums[stat.Name].Mem += stat.Mem
			sentBytes := stat.Bandwidth[0]
			recvBytes := stat.Bandwidth[1]
			if sentBytes == 0 && recvBytes == 0 && (stat.NetworkSent != 0 || stat.NetworkRecv != 0) {
				sentBytes = uint64(stat.NetworkSent * 1024 * 1024)
				recvBytes = uint64(stat.NetworkRecv * 1024 * 1024)
			}
			sums[stat.Name].Bandwidth[0] += sentBytes
			sums[stat.Name].Bandwidth[1] += recvBytes
			if stat.DiskIO != nil {
				averages := diskIOAverages[stat.Name]
				if averages == nil {
					averages = &diskIOAverage{}
					diskIOAverages[stat.Name] = averages
				}
				averages.Add(*stat)
			}
		}
	}

	result := make([]container.Stats, 0, len(sums))
	for _, value := range sums {
		var diskIO *[2]uint64
		var diskIOAggregation *[5]uint64
		if averages := diskIOAverages[value.Name]; averages != nil {
			diskIO = &[2]uint64{averages.Value(0), averages.Value(1)}
			diskIOAggregation = &[5]uint64{averages.read[0], averages.read[1], averages.write[0], averages.write[1], averages.count}
		}
		result = append(result, container.Stats{
			Name:              value.Name,
			Cpu:               twoDecimals(value.Cpu / count),
			Mem:               twoDecimals(value.Mem / count),
			Bandwidth:         [2]uint64{uint64(float64(value.Bandwidth[0]) / count), uint64(float64(value.Bandwidth[1]) / count)},
			DiskIO:            diskIO,
			DiskIOAggregation: diskIOAggregation,
		})
	}
	return result
}

type diskIOAverage struct {
	read  [2]uint64
	write [2]uint64
	count uint64
}

func (average *diskIOAverage) Add(stat container.Stats) {
	if aggregation := stat.DiskIOAggregation; aggregation != nil && aggregation[4] > 0 {
		addUint128(&average.read, aggregation[0], aggregation[1])
		addUint128(&average.write, aggregation[2], aggregation[3])
		if math.MaxUint64-average.count < aggregation[4] {
			average.count = math.MaxUint64
		} else {
			average.count += aggregation[4]
		}
		return
	}
	addUint128(&average.read, stat.DiskIO[0], 0)
	addUint128(&average.write, stat.DiskIO[1], 0)
	if average.count < math.MaxUint64 {
		average.count++
	}
}

func addUint128(sum *[2]uint64, low, high uint64) {
	var carry uint64
	sum[0], carry = bits.Add64(sum[0], low, 0)
	sum[1], carry = bits.Add64(sum[1], high, carry)
	if carry != 0 {
		sum[0], sum[1] = math.MaxUint64, math.MaxUint64
	}
}

func (average *diskIOAverage) Value(index int) uint64 {
	sum := average.read
	if index == 1 {
		sum = average.write
	}
	if sum[1] >= average.count {
		return math.MaxUint64
	}
	value, _ := bits.Div64(sum[1], sum[0], average.count)
	return value
}

// AverageProxmoxStats calculates the average stats of pve_stats records. Records
// must be in creation order so the latest guest name is kept.
func AverageProxmoxStats(records []StatsRecord) []proxmox.GuestStats {
	allStats := make([][]proxmox.GuestStats, 0, len(records))
	for _, record := range records {
		var gs []proxmox.GuestStats
		if err := json.Unmarshal(record.Stats, &gs); err != nil {
			return []proxmox.GuestStats{}
		}
		allStats = append(allStats, gs)
	}
	return AverageProxmoxStatsSlice(allStats)
}

// AverageProxmoxStatsSlice averages guest stats by VMID across records. Only
// running guests are stored, so a guest missing from a record was not running
// and counts as zero, which keeps stacked totals consistent with host usage.
func AverageProxmoxStatsSlice(records [][]proxmox.GuestStats) []proxmox.GuestStats {
	if len(records) == 0 {
		return []proxmox.GuestStats{}
	}
	type sum struct {
		name          string
		cpu, mem      float64
		netIO, diskIO [2]float64
	}
	sums := make(map[uint32]*sum)
	for _, guests := range records {
		for i := range guests {
			g := &guests[i]
			s, ok := sums[g.VMID]
			if !ok {
				s = &sum{}
				sums[g.VMID] = s
			}
			s.name = g.Name
			s.cpu += g.Cpu
			s.mem += g.Mem
			for j := range 2 {
				s.netIO[j] += float64(g.NetIO[j])
				s.diskIO[j] += float64(g.DiskIO[j])
			}
		}
	}

	count := float64(len(records))
	result := make([]proxmox.GuestStats, 0, len(sums))
	for vmid, s := range sums {
		result = append(result, proxmox.GuestStats{
			VMID:   vmid,
			Name:   s.name,
			Cpu:    twoDecimals(s.cpu / count),
			Mem:    twoDecimals(s.mem / count),
			NetIO:  [2]uint64{uint64(s.netIO[0] / count), uint64(s.netIO[1] / count)},
			DiskIO: [2]uint64{uint64(s.diskIO[0] / count), uint64(s.diskIO[1] / count)},
		})
	}
	slices.SortFunc(result, func(a, b proxmox.GuestStats) int { return cmp.Compare(a.VMID, b.VMID) })
	return result
}

// AverageMonitorStats merges probe counts and response sums, preserving their
// weights through every retention tier. Failed probes do not contribute latency.
func (rm *RecordManager) AverageMonitorStats(db dbx.Builder, monitorID, recordType string, createdAfter int64) (monitor.Stats, int, error) {
	var result struct {
		monitor.Stats
		Count int `db:"count"`
	}
	err := db.Select(
		"COUNT(*) AS count",
		"COALESCE(SUM(total_count), 0) AS total_count",
		"COALESCE(SUM(success_count), 0) AS success_count",
		"COALESCE(SUM(res_sum), 0) AS res_sum",
		"COALESCE(MIN(CASE WHEN success_count > 0 THEN res_min END), 0) AS res_min",
		"COALESCE(MAX(CASE WHEN success_count > 0 THEN res_max END), 0) AS res_max",
	).From("network_monitor_stats").Where(dbx.NewExp(
		"monitor={:monitor} AND type={:type} AND created>{:created}",
		dbx.Params{"monitor": monitorID, "type": recordType, "created": createdAfter},
	)).One(&result)
	if err != nil {
		return monitor.Stats{}, 0, err
	}
	if result.SuccessCount > 0 {
		result.ResAvg = twoDecimals(float64(result.ResponseSum) / float64(result.SuccessCount))
	}
	if result.TotalCount > 0 {
		result.Loss = twoDecimals(float64(result.TotalCount-result.SuccessCount) * 100 / float64(result.TotalCount))
	}
	return result.Stats, result.Count, nil
}

/* Round float to two decimals */
const gb = 1024 * 1024 * 1024

// memoryBytes returns memory bytes, swap bytes, and max used memory bytes for a record,
// converting the deprecated GB fields of records created before 0.21.1.
//
// TODO: remove the GB conversion when the deprecated fields are removed. Hubs upgraded from
// versions before 0.21.1 average pre-upgrade records only in the first few hours after upgrade.
func memoryBytes(stats *system.Stats) (mem [4]uint64, swap [2]uint64, maxUsed uint64) {
	mem, swap, maxUsed = stats.MemBytes, stats.SwapBytes, stats.MaxMemBytes
	if mem == [4]uint64{} {
		mem = [4]uint64{
			uint64(stats.Mem * gb),
			uint64(stats.MemUsed * gb),
			uint64(stats.MemBuffCache * gb),
			uint64(stats.MemZfsArc * gb),
		}
	}
	if swap == [2]uint64{} {
		swap = [2]uint64{uint64(stats.Swap * gb), uint64(stats.SwapUsed * gb)}
	}
	if maxUsed == 0 {
		maxUsed = uint64(stats.MaxMem * gb)
	}
	return mem, swap, maxUsed
}

func bytesToGigabytes(b uint64) float64 {
	return twoDecimals(float64(b) / gb)
}

func twoDecimals(value float64) float64 {
	return math.Round(value*100) / 100
}
