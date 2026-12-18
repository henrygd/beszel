import { useStore } from "@nanostores/react"
import { useContext, useMemo } from "react"
import { syncByNearestTime } from "@/lib/chart-sync"
import { $chartSync } from "@/lib/stores"
import { ChartSyncGroup } from "./sync-group"

/**
 * Hides the tooltip box on charts that aren't hovered or keyboard-focused, leaving only the
 * cursor and active dots
 */
const crosshairClass = "[&:not(:hover):not(:focus-within)_.recharts-tooltip-wrapper]:hidden"

/**
 * Returns recharts props and container class for the user's chart sync setting.
 * Off-screen charts (`visible` false) don't join the sync group, so hovering one chart only
 * re-renders the charts the user can see instead of every chart on the page.
 */
export function useChartSync(visible: boolean) {
	const mode = useStore($chartSync)
	const syncId = useContext(ChartSyncGroup)
	return useMemo(() => {
		if (mode === "off") {
			return { syncProps: undefined, className: undefined }
		}
		return {
			syncProps: visible ? { syncId, syncMethod: syncByNearestTime } : undefined,
			className: mode === "crosshair" ? crosshairClass : undefined,
		}
	}, [mode, syncId, visible])
}
