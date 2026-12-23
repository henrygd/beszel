import type { SystemStatsRecord } from "@/types"

/** Whether a disk has any I/O to chart. Filesystems without I/O counters, such as tmpfs, only report zeros.
 * The cumulative totals keep the chart for disks that are just idle. Agents before 0.19.0 don't send them. */
export function hasDiskIO(records: SystemStatsRecord[], extraFsName?: string): boolean {
	return records.some(({ stats }) => {
		if (extraFsName) {
			const fs = stats?.efs?.[extraFsName]
			return !!(fs?.tr || fs?.tw || fs?.rb || fs?.wb)
		}
		return !!(stats?.diot?.some(Boolean) || stats?.dio?.some(Boolean))
	})
}
