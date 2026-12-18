import { t } from "@lingui/core/macro"
import { MoreHorizontalIcon } from "lucide-react"
import { useState } from "react"
import AreaChartDefault from "@/components/charts/area-chart"
import ChartTimeSelect from "@/components/charts/chart-time-select"
import { useNetworkInterfaces } from "@/components/charts/hooks"
import { DialogTitle } from "@/components/ui/dialog"
import { IconButton } from "@/components/ui/icon-button"
import { Sheet, SheetContent, SheetTrigger } from "@/components/ui/sheet"
import { Os } from "@/lib/enums"
import { decimalString, toFixedFloat } from "@/lib/utils"
import type { ChartData, SystemStatsRecord } from "@/types"
import { ChartCard } from "../chart-card"

interface NetworkErrorsProps {
	chartData: ChartData
	grid: boolean
	dataEmpty: boolean
	os?: Os
}

const tickFormatter = (value: number) => `${toFixedFloat(value, 2)}`
const contentFormatter = ({ value }: { value: number }) => decimalString(value, 0)

/** Series in the order they are shown, with their index in `nie` */
function getSeries(os?: Os) {
	const series = [
		{ index: 1, label: t`Errors Received`, color: 2 },
		{ index: 0, label: t`Errors Sent`, color: 5 },
		{ index: 3, label: t`Discards Received`, color: 1 },
		{ index: 2, label: t`Discards Sent`, color: 3 },
	]
	// macOS doesn't report discards of received packets
	return os === Os.Darwin ? series.filter(({ index }) => index !== 3) : series
}

/** Sum a `nie` count across all interfaces */
function sumErrors({ stats }: SystemStatsRecord, index: number) {
	return stats?.nie && Object.values(stats.nie).reduce((total, counts) => total + counts[index], 0)
}

export function NetworkErrorsChart(props: NetworkErrorsProps) {
	const { chartData, grid, dataEmpty, os } = props
	// older agents don't send error counts
	if (!chartData.systemStats?.at(-1)?.stats?.nie) {
		return null
	}
	return (
		<ChartCard
			empty={dataEmpty}
			grid={grid}
			title={t`Network Errors & Discards`}
			description={t`Packet errors and discards since the previous data point`}
			legend={true}
			cornerEl={<NetworkErrorsSheet {...props} />}
		>
			<AreaChartDefault
				chartData={chartData}
				dataPoints={getSeries(os).map(({ index, label, color }) => ({
					label,
					color,
					opacity: 0.2,
					dataKey: (data: SystemStatsRecord) => sumErrors(data, index),
				}))}
				tickFormatter={tickFormatter}
				contentFormatter={contentFormatter}
				legend={true}
			/>
		</ChartCard>
	)
}

/** Button that opens a sheet with one chart per series, split by interface */
function NetworkErrorsSheet({ chartData, grid, dataEmpty, os }: NetworkErrorsProps) {
	const [open, setOpen] = useState(false)
	const netInterfaces = useNetworkInterfaces(chartData.systemStats.at(-1)?.stats?.ni)
	const showLegend = netInterfaces.length < 15

	return (
		<Sheet open={open} onOpenChange={setOpen}>
			<DialogTitle className="sr-only">{t`Network Errors & Discards`}</DialogTitle>
			<SheetTrigger asChild>
				<IconButton
					label={t`View more`}
					variant="outline"
					size="icon"
					className="shrink-0 max-sm:absolute max-sm:top-0 max-sm:end-0"
				>
					<MoreHorizontalIcon />
				</IconButton>
			</SheetTrigger>
			<SheetContent aria-describedby={undefined} className="overflow-auto w-200 !max-w-full p-4 sm:p-6">
				<ChartTimeSelect className="w-[calc(100%-2em)] bg-card" agentVersion={chartData.agentVersion} />
				{getSeries(os).map(({ index, label }) => (
					<ChartCard
						key={index}
						empty={dataEmpty}
						grid={grid}
						title={label}
						description={t`Count per interface since the previous data point`}
						legend={showLegend}
						className="min-h-auto"
					>
						<AreaChartDefault
							chartData={chartData}
							itemSorter={(a, b) => b.value - a.value}
							dataPoints={netInterfaces.errors(index)}
							legend={showLegend}
							tickFormatter={tickFormatter}
							contentFormatter={contentFormatter}
						/>
					</ChartCard>
				))}
			</SheetContent>
		</Sheet>
	)
}
