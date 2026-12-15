import type { SystemStats } from "@/types"

export function getGpuChartData(systemStats: readonly { stats?: Pick<SystemStats, "g"> }[]) {
	let lastGpus: SystemStats["g"]
	let hasGpuEnginesData = false
	let hasGpuPowerData = false

	// A restarting agent can report a few samples before its GPU collector is
	// ready. Use the newest sample with GPU data rather than the newest sample.
	for (let i = systemStats.length - 1; i >= 0; i--) {
		const gpus = systemStats[i].stats?.g
		if (!gpus) continue

		for (const gpu of Object.values(gpus)) {
			lastGpus ??= gpus
			hasGpuEnginesData ||= gpu.e !== undefined
			hasGpuPowerData ||= gpu.p !== undefined || gpu.pp !== undefined
			if (hasGpuEnginesData && hasGpuPowerData) break
		}
		if (hasGpuEnginesData && hasGpuPowerData) break
	}

	return { lastGpus, hasGpuData: lastGpus !== undefined, hasGpuEnginesData, hasGpuPowerData }
}
