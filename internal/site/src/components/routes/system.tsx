import { memo, useState } from "react"
import { t } from "@lingui/core/macro"
import { Trans } from "@lingui/react/macro"
import { compareSemVer, parseSemVer, supportsNetworkMonitors } from "@/lib/utils"
import { SystemStatus } from "@/lib/enums"
import type { GPUData } from "@/types"
import { Tabs, TabsContent, TabsList, TabsTrigger } from "@/components/ui/tabs"
import InfoBar from "./system/info-bar"
import { dockerOrPodman } from "./system/chart-data"
import { useSystemData } from "./system/use-system-data"
import { CpuChart, ContainerCpuChart } from "./system/charts/cpu-charts"
import { MemoryChart, ContainerMemoryChart, SwapChart } from "./system/charts/memory-charts"
import { RootDiskCharts, ExtraFsCharts } from "./system/charts/disk-charts"
import { ZfsCharts } from "./system/charts/storage-pool-charts"
import { BandwidthChart, ContainerNetworkChart } from "./system/charts/network-charts"
import { TemperatureChart, FanChart, BatteryChart } from "./system/charts/sensor-charts"
import { NetworkErrorsChart } from "./system/charts/network-errors-chart"
import { WiFiChart } from "./system/charts/wifi-chart"
import { TcpConnectionsChart } from "./system/charts/tcp-connections-chart"
import { GpuPowerChart, GpuCharts } from "./system/charts/gpu-charts"
import { ProxmoxCharts } from "./system/charts/proxmox-charts"
import {
	LazyContainersTable,
	LazyNetworkMonitorsTable,
	LazyPackageUpdatesTable,
	LazyProxmoxTable,
	LazySmartTable,
	LazySystemdTable,
	LazyZfsTable,
	ProxmoxTable,
	SystemdTable,
} from "./system/lazy-tables"
import { LoadAverageChart } from "./system/charts/load-average-chart"
import { ContainerIcon, CpuIcon, HardDriveIcon, NetworkIcon, PackageIcon, TerminalSquareIcon } from "lucide-react"
import { GpuIcon, ProxmoxIcon } from "../ui/icons"
import ContainersTable from "../containers-table/containers-table"

const SEMVER_0_14_0 = parseSemVer("0.14.0")
const SEMVER_0_15_0 = parseSemVer("0.15.0")

export default memo(function SystemDetail({ id }: { id: string }) {
	const systemData = useSystemData(id)

	const {
		system,
		systemStats,
		containerData,
		chartData,
		containerChartConfigs,
		pveData,
		details,
		grid,
		setGrid,
		displayMode,
		setDisplayMode,
		chartSync,
		setChartSync,
		activeTab,
		setActiveTab,
		mountedTabs,
		tabsRef,
		maxValues,
		isLongerChart,
		showMax,
		dataEmpty,
		isPodman,
		lastGpus,
		hasGpuData,
		hasGpuEnginesData,
		hasGpuPowerData,
	} = systemData

	// extra margin to add to bottom of page, specifically for temperature chart,
	// where the tooltip can go past the bottom of the page if lots of sensors
	const [pageBottomExtraMargin, setPageBottomExtraMargin] = useState(0)

	if (!system.id) {
		return null
	}

	// system info hints let tabs and charts render before stats load, avoiding layout shift
	// cn[1] also counts crashed containers, which can be the only ones left
	const hasContainers = !!system.info.cn?.[0] || !!system.info.cn?.[1] || containerData.length > 0
	const hasContainerDiskIo = Object.keys(containerChartConfigs.diskio).length > 0
	const maybeHasSmartData = compareSemVer(chartData.agentVersion, SEMVER_0_15_0) >= 0
	const hasContainersTable = hasContainers && compareSemVer(chartData.agentVersion, SEMVER_0_14_0) >= 0
	const hasSystemd = system.info.sv
	const os = details?.os ?? system.info.os
	const hasGpu = system.info.g !== undefined || hasGpuData || hasGpuPowerData
	const hasProxmox = pveData.length > 0 || !!system.info?.pvc
	const hasZfs = Object.keys(systemStats.at(-1)?.stats?.z ?? {}).length > 0
	const hasNetworkMonitors = supportsNetworkMonitors(system)
	// Counts key the table so it refetches the list only after a new check. The last
	// known counts stay visible while the system is offline. pu[2] counts apt packages
	// held back by phasing, which are not in the total.
	const pu = system.info.pu
	const packageUpdates = pu && (pu[0] || pu[2]) ? pu.join(",") : ""

	// keep tabsRef in sync for keyboard navigation
	const tabs = ["core", "network", "disk"]
	if (hasGpu) tabs.push("gpu")
	if (hasContainers) tabs.push("containers")
	if (hasProxmox) tabs.push("proxmox")
	if (hasSystemd) tabs.push("services")
	if (packageUpdates) tabs.push("updates")
	tabsRef.current = tabs

	// shared chart props
	const coreProps = { chartData, grid, dataEmpty, showMax, isLongerChart, maxValues }

	// details are not loaded for older agents, fall back to the deprecated info field like the info bar
	const osType = details?.os ?? system.info?.os

	function defaultLayout() {
		return (
			<>
				{/* main charts */}
				<div className="grid xl:grid-cols-2 gap-4">
					<CpuChart {...coreProps} />

					{hasContainers && (
						<ContainerCpuChart
							chartData={chartData}
							grid={grid}
							dataEmpty={dataEmpty}
							isPodman={isPodman}
							cpuConfig={containerChartConfigs.cpu}
						/>
					)}

					<MemoryChart {...coreProps} />

					{hasContainers && (
						<ContainerMemoryChart
							chartData={chartData}
							grid={grid}
							dataEmpty={dataEmpty}
							isPodman={isPodman}
							memoryConfig={containerChartConfigs.memory}
						/>
					)}

					<LoadAverageChart chartData={chartData} grid={grid} dataEmpty={dataEmpty} />

					<TemperatureChart {...coreProps} />

					<RootDiskCharts systemData={systemData} />

					<BandwidthChart {...coreProps} systemStats={systemStats} />

					{hasContainers && (
						<ContainerNetworkChart
							chartData={chartData}
							grid={grid}
							dataEmpty={dataEmpty}
							isPodman={isPodman}
							networkConfig={containerChartConfigs.network}
						/>
					)}

					{hasContainerDiskIo && (
						<ContainerNetworkChart
							chartData={chartData}
							grid={grid}
							dataEmpty={dataEmpty}
							isPodman={isPodman}
							networkConfig={containerChartConfigs.diskio}
							io="disk"
							title={dockerOrPodman(t`Docker Disk I/O`, isPodman)}
							description={t`Disk throughput of containers`}
						/>
					)}

					<NetworkErrorsChart chartData={chartData} grid={grid} dataEmpty={dataEmpty} os={os} />

					<TcpConnectionsChart chartData={chartData} grid={grid} dataEmpty={dataEmpty} />

					<SwapChart chartData={chartData} grid={grid} dataEmpty={dataEmpty} systemData={systemData} />

					<FanChart {...coreProps} />

					<BatteryChart system={system} {...coreProps} />
					<WiFiChart system={system} {...coreProps} />

					{hasGpuPowerData && <GpuPowerChart chartData={chartData} grid={grid} dataEmpty={dataEmpty} />}
				</div>

				{pveData.length > 0 && (
					<div className="grid xl:grid-cols-2 gap-4">
						<ProxmoxCharts systemData={systemData} />
					</div>
				)}

				{hasGpuData && lastGpus && (
					<GpuCharts
						chartData={chartData}
						grid={grid}
						dataEmpty={dataEmpty}
						lastGpus={lastGpus as Record<string, GPUData>}
						hasGpuEnginesData={hasGpuEnginesData}
					/>
				)}

				<ExtraFsCharts systemData={systemData} />

				{hasZfs && <ZfsCharts systemData={systemData} />}

				{hasZfs && <LazyZfsTable systemId={system.id} />}

				{maybeHasSmartData && <LazySmartTable systemId={system.id} />}

				{hasProxmox && <LazyProxmoxTable systemId={system.id} />}

				{hasContainersTable && <LazyContainersTable systemId={system.id} />}

				{hasSystemd && <LazySystemdTable systemId={system.id} os={osType} />}

				{packageUpdates && (
					<LazyPackageUpdatesTable
						systemId={system.id}
						counts={packageUpdates}
						isOnline={system.status === SystemStatus.Up}
					/>
				)}

				{hasNetworkMonitors && <LazyNetworkMonitorsTable systemId={system.id} />}
			</>
		)
	}

	function tabbedLayout() {
		return (
			<Tabs value={activeTab} onValueChange={setActiveTab} className="contents">
				<TabsList className="h-11 p-1.5 w-full shadow-xs overflow-auto justify-start">
					<TabsTrigger value="core" className="w-full flex items-center gap-1.5">
						<CpuIcon className="size-3.5" />
						<Trans context="Core system metrics">Core</Trans>
					</TabsTrigger>
					<TabsTrigger value="network" className="w-full flex items-center gap-1.5">
						<NetworkIcon className="size-3.5" />
						<Trans>Network</Trans>
					</TabsTrigger>
					<TabsTrigger value="disk" className="w-full flex items-center gap-1.5">
						<HardDriveIcon className="size-3.5" />
						<Trans>Disk</Trans>
					</TabsTrigger>
					{hasGpu && (
						<TabsTrigger value="gpu" className="w-full flex items-center gap-2">
							<GpuIcon className="size-3.5" />
							<Trans>GPU</Trans>
						</TabsTrigger>
					)}
					{hasContainers && (
						<TabsTrigger value="containers" className="w-full flex items-center gap-2">
							<ContainerIcon className="size-3.5" />
							<Trans>Containers</Trans>
						</TabsTrigger>
					)}
					{hasProxmox && (
						<TabsTrigger value="proxmox" className="w-full flex items-center gap-2">
							<ProxmoxIcon className="size-3.5" />
							Proxmox
						</TabsTrigger>
					)}
					{hasSystemd && (
						<TabsTrigger value="services" className="w-full flex items-center gap-2">
							<TerminalSquareIcon className="size-3.5" />
							<Trans>Services</Trans>
						</TabsTrigger>
					)}
					{packageUpdates && (
						<TabsTrigger value="updates" className="w-full flex items-center gap-2">
							<PackageIcon className="size-3.5" />
							<Trans>Updates</Trans>
						</TabsTrigger>
					)}
				</TabsList>

				<TabsContent value="core" forceMount className={activeTab === "core" ? "contents" : "hidden"}>
					<div className="grid xl:grid-cols-2 gap-4">
						<CpuChart {...coreProps} />
						<LoadAverageChart chartData={chartData} grid={grid} dataEmpty={dataEmpty} />
						<MemoryChart {...coreProps} />
						<SwapChart chartData={chartData} grid={grid} dataEmpty={dataEmpty} systemData={systemData} />
						<TemperatureChart {...coreProps} setPageBottomExtraMargin={setPageBottomExtraMargin} />
						<FanChart {...coreProps} />
						<BatteryChart system={system} {...coreProps} />
						{pageBottomExtraMargin > 0 && <div style={{ marginBottom: pageBottomExtraMargin }}></div>}
					</div>
				</TabsContent>

				<TabsContent value="network" forceMount className={activeTab === "network" ? "contents" : "hidden"}>
					{mountedTabs.has("network") && (
						<>
							<div className="grid xl:grid-cols-2 gap-4">
								<BandwidthChart {...coreProps} systemStats={systemStats} />
								<NetworkErrorsChart chartData={chartData} grid={grid} dataEmpty={dataEmpty} os={os} />
								<WiFiChart system={system} {...coreProps} />
								<TcpConnectionsChart chartData={chartData} grid={grid} dataEmpty={dataEmpty} />
							</div>
							{hasNetworkMonitors && <LazyNetworkMonitorsTable systemId={system.id} />}
						</>
					)}
				</TabsContent>

				<TabsContent value="disk" forceMount className={activeTab === "disk" ? "contents" : "hidden"}>
					{mountedTabs.has("disk") && (
						<>
							<div className="grid xl:grid-cols-2 gap-4">
								<RootDiskCharts systemData={systemData} />
							</div>
							<ExtraFsCharts systemData={systemData} />
							{hasZfs && <ZfsCharts systemData={systemData} />}
							{hasZfs && <LazyZfsTable systemId={system.id} />}
							{maybeHasSmartData && <LazySmartTable systemId={system.id} />}
						</>
					)}
				</TabsContent>

				{hasGpu && (
					<TabsContent value="gpu" forceMount className={activeTab === "gpu" ? "contents" : "hidden"}>
						<GpuCharts
							chartData={chartData}
							grid={grid}
							dataEmpty={dataEmpty}
							lastGpus={(lastGpus ?? {}) as Record<string, GPUData>}
							hasGpuEnginesData={hasGpuEnginesData}
						>
							{hasGpuPowerData && <GpuPowerChart chartData={chartData} grid={grid} dataEmpty={dataEmpty} />}
						</GpuCharts>
					</TabsContent>
				)}

				{hasContainers && (
					<TabsContent value="containers" forceMount className={activeTab === "containers" ? "contents" : "hidden"}>
						{mountedTabs.has("containers") && (
							<>
								<div className="grid xl:grid-cols-2 gap-4">
									<ContainerCpuChart
										chartData={chartData}
										grid={grid}
										dataEmpty={dataEmpty}
										isPodman={isPodman}
										cpuConfig={containerChartConfigs.cpu}
									/>
									<ContainerMemoryChart
										chartData={chartData}
										grid={grid}
										dataEmpty={dataEmpty}
										isPodman={isPodman}
										memoryConfig={containerChartConfigs.memory}
									/>
									<ContainerNetworkChart
										chartData={chartData}
										grid={grid}
										dataEmpty={dataEmpty}
										isPodman={isPodman}
										networkConfig={containerChartConfigs.network}
									/>
									{hasContainerDiskIo && (
										<ContainerNetworkChart
											chartData={chartData}
											grid={grid}
											dataEmpty={dataEmpty}
											isPodman={isPodman}
											networkConfig={containerChartConfigs.diskio}
											io="disk"
											title={dockerOrPodman(t`Docker Disk I/O`, isPodman)}
											description={t`Disk throughput of containers`}
										/>
									)}
								</div>
								{hasContainersTable && <ContainersTable systemId={system.id} />}
							</>
						)}
					</TabsContent>
				)}

				{hasProxmox && (
					<TabsContent value="proxmox" forceMount className={activeTab === "proxmox" ? "contents" : "hidden"}>
						{mountedTabs.has("proxmox") && (
							<>
								{pveData.length > 0 && (
									<div className="grid xl:grid-cols-2 gap-4">
										<ProxmoxCharts systemData={systemData} />
									</div>
								)}
								<ProxmoxTable key={system.id} systemId={system.id} />
							</>
						)}
					</TabsContent>
				)}

				{hasSystemd && (
					<TabsContent value="services" forceMount className={activeTab === "services" ? "contents" : "hidden"}>
						{mountedTabs.has("services") && <SystemdTable systemId={system.id} os={osType} />}
					</TabsContent>
				)}

				{packageUpdates && (
					<TabsContent value="updates" forceMount className={activeTab === "updates" ? "contents" : "hidden"}>
						{mountedTabs.has("updates") && (
							<LazyPackageUpdatesTable
								systemId={system.id}
								counts={packageUpdates}
								isOnline={system.status === SystemStatus.Up}
							/>
						)}
					</TabsContent>
				)}
			</Tabs>
		)
	}

	return (
		<div className="grid gap-4 mb-14 overflow-x-clip">
			{/* system info */}
			<InfoBar
				system={system}
				chartData={chartData}
				grid={grid}
				setGrid={setGrid}
				displayMode={displayMode}
				setDisplayMode={setDisplayMode}
				chartSync={chartSync}
				setChartSync={setChartSync}
				details={details}
			/>

			{displayMode === "tabs" ? tabbedLayout() : defaultLayout()}
		</div>
	)
})
