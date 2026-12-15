/** Bytes in one gigabyte. Matches the pre-0.21.1 memory fields. */
const gb = 1024 ** 3

type MemoryTotalStats = {
	/** memory bytes [total, used, buffer + cache, zfs arc] */
	mem?: readonly number[]
	/** @deprecated total memory (gb) */
	m?: number
}

/**
 * Total RAM in bytes for one sample.
 * A missing field stays missing: undefined is not turned into 0.
 * When `mem[0]` is present, including 0, it wins over the deprecated GB field.
 */
export function memoryTotalBytes(stats?: MemoryTotalStats): number | undefined {
	const bytes = stats?.mem?.[0]
	if (typeof bytes === "number" && Number.isFinite(bytes)) {
		return bytes
	}
	const gigabytes = stats?.m
	if (typeof gigabytes !== "number" || !Number.isFinite(gigabytes)) {
		return undefined
	}
	return gigabytes * gb
}

/**
 * Y domain for the memory chart, from the totals in the current window.
 * Undefined when the window has no positive total, so the chart can leave
 * the axis scale to Recharts instead of forcing [0, 0] or [0, "auto"].
 */
export function memoryTotalDomain(records: { stats?: MemoryTotalStats }[]): [0, number] | undefined {
	let max: number | undefined
	for (const record of records) {
		const total = memoryTotalBytes(record.stats)
		if (total === undefined) {
			continue
		}
		max = max === undefined ? total : Math.max(max, total)
	}
	if (max === undefined || !(max > 0)) {
		return undefined
	}
	return [0, max]
}
