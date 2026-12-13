import { t } from "@lingui/core/macro"
import { $proxmoxFilter } from "@/lib/stores"
import type { SystemData } from "../use-system-data"
import { ContainerCpuChart } from "./cpu-charts"
import { ContainerMemoryChart } from "./memory-charts"
import { ContainerNetworkChart } from "./network-charts"

/** Stacked per-guest charts for Proxmox VE virtual machines and containers */
export function ProxmoxCharts({ systemData }: { systemData: SystemData }) {
	const { chartData, grid, dataEmpty, pveData, pveChartConfigs } = systemData
	if (!pveData.length) {
		return null
	}
	const shared = {
		chartData,
		grid,
		dataEmpty,
		isPodman: false,
		customData: pveData,
		filterStore: $proxmoxFilter,
	}
	return (
		<>
			<ContainerCpuChart
				{...shared}
				cpuConfig={pveChartConfigs.cpu}
				title={t`Proxmox CPU Usage`}
				description={t`CPU utilization of VMs and LXC containers`}
			/>
			<ContainerMemoryChart
				{...shared}
				memoryConfig={pveChartConfigs.memory}
				title={t`Proxmox Memory Usage`}
				description={t`Memory usage of VMs and LXC containers`}
			/>
			<ContainerNetworkChart
				{...shared}
				networkConfig={pveChartConfigs.network}
				title={t`Proxmox Network I/O`}
				description={t`Network traffic of VMs and LXC containers`}
			/>
			{Object.keys(pveChartConfigs.diskio).length > 0 && (
				<ContainerNetworkChart
					{...shared}
					io="disk"
					networkConfig={pveChartConfigs.diskio}
					title={t`Proxmox Disk I/O`}
					description={t`Disk throughput of VMs and LXC containers`}
				/>
			)}
		</>
	)
}
