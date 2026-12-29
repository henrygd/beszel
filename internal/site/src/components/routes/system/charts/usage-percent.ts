import { useStore } from "@nanostores/react"
import { $userSettings } from "@/lib/stores"
import { decimalString, toFixedFloat } from "@/lib/utils"

/** Whether the user chose to show memory, swap, disk and inode usage as a percent of the total. */
export const usePercentUsage = () => useStore($userSettings, { keys: ["usageChartUnit"] }).usageChartUnit === "percent"

/** Converts a value to a percent of the total, or null if the total is unknown. */
export const toPercent = (value: number | null | undefined, total: number | null | undefined) =>
	value == null ? value : total ? (value / total) * 100 : null

export const percentTickFormatter = (value: number) => `${toFixedFloat(value, value >= 10 ? 0 : 1)}%`

export const percentContentFormatter = ({ value }: { value: number }) => `${decimalString(value)}%`
