import { createContext } from "react"

/**
 * recharts syncId for charts below this provider. Sheets provide their own group so hovering a
 * chart in a sheet doesn't open tooltips on the page charts behind it. Kept dependency-free so
 * generic UI primitives can provide it without importing chart or store modules.
 */
export const ChartSyncGroup = createContext("beszel")
