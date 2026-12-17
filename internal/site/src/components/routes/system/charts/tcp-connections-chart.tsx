import { t } from "@lingui/core/macro"
import LineChartDefault from "@/components/charts/line-chart"
import { decimalString } from "@/lib/utils"
import type { ChartData } from "@/types"
import { ChartCard } from "../chart-card"

const formatCount = (value: number) => decimalString(value, 0)

export function TcpConnectionsChart({
	chartData,
	grid,
	dataEmpty,
}: {
	chartData: ChartData
	grid: boolean
	dataEmpty: boolean
}) {
	if (!chartData.systemStats?.at(-1)?.stats.tcp) {
		return null
	}
	return (
		<ChartCard
			empty={dataEmpty}
			grid={grid}
			title={t`TCP Connections`}
			description={t`TCP sockets by state. Established includes close wait.`}
			legend={true}
		>
			<LineChartDefault
				chartData={chartData}
				contentFormatter={(item) => formatCount(item.value)}
				tickFormatter={formatCount}
				legend={true}
				// the total at index 2 isn't charted, as it mostly repeats these plus listening sockets
				dataPoints={[
					{
						label: t({ message: `Established`, comment: "TCP connection state" }),
						color: "hsl(217, 91%, 60%)", // Blue
						dataKey: ({ stats }) => stats?.tcp?.[0],
					},
					{
						label: t({ message: `Time wait`, comment: "TCP connection state" }),
						color: "hsl(25, 95%, 53%)", // Orange
						dataKey: ({ stats }) => stats?.tcp?.[1],
					},
				]}
			/>
		</ChartCard>
	)
}
