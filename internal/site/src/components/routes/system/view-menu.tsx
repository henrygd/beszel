import { Trans, useLingui } from "@lingui/react/macro"
import { useStore } from "@nanostores/react"
import { Settings2Icon } from "lucide-react"
import { type ReactNode, useId } from "react"
import { Button } from "@/components/ui/button"
import {
	DropdownMenu,
	DropdownMenuContent,
	DropdownMenuLabel,
	DropdownMenuRadioGroup,
	DropdownMenuSegmentItem,
	DropdownMenuTrigger,
} from "@/components/ui/dropdown-menu"
import { queueUserSettings } from "@/lib/api"
import { $userSettings } from "@/lib/stores"
import type { ChartSync, UserSettings } from "@/types"

/** A labelled row of mutually exclusive options. Selecting one keeps the menu open. */
function ViewOption<T extends string>({
	label,
	value,
	onChange,
	options,
	className,
}: {
	label: ReactNode
	value: T
	onChange: (value: T) => void
	options: { value: T; label: ReactNode }[]
	className?: string
}) {
	const labelId = useId()
	return (
		<div className={className}>
			<DropdownMenuLabel id={labelId} className="px-0.5 pt-0 pb-2.5 text-xs font-medium text-muted-foreground">
				{label}
			</DropdownMenuLabel>
			<DropdownMenuRadioGroup
				aria-labelledby={labelId}
				className="flex gap-0.5 rounded-md bg-muted p-0.5"
				value={value}
				onValueChange={(v) => onChange(v as T)}
			>
				{options.map((option) => (
					<DropdownMenuSegmentItem key={option.value} value={option.value} onSelect={(e) => e.preventDefault()}>
						{option.label}
					</DropdownMenuSegmentItem>
				))}
			</DropdownMenuRadioGroup>
		</div>
	)
}

function setCpuFixed(cpuFixed: boolean) {
	$userSettings.setKey("cpuFixed", cpuFixed)
	queueUserSettings({ cpuFixed })
}

function setSwapChart(swapChart: UserSettings["swapChart"]) {
	$userSettings.setKey("swapChart", swapChart)
	queueUserSettings({ swapChart })
}

function setUsageChartUnit(usageChartUnit: UserSettings["usageChartUnit"]) {
	$userSettings.setKey("usageChartUnit", usageChartUnit)
	queueUserSettings({ usageChartUnit })
}

function setContainerColors(containerColors: UserSettings["containerColors"]) {
	$userSettings.setKey("containerColors", containerColors)
	queueUserSettings({ containerColors })
}

export function ViewMenu({
	grid,
	setGrid,
	displayMode,
	setDisplayMode,
	chartSync,
	setChartSync,
}: {
	grid: boolean
	setGrid: (grid: boolean) => void
	displayMode: "default" | "tabs"
	setDisplayMode: (mode: "default" | "tabs") => void
	chartSync: ChartSync
	setChartSync: (mode: ChartSync) => void
}) {
	const { t } = useLingui()
	const { cpuFixed, containerColors, swapChart, usageChartUnit } = useStore($userSettings, {
		keys: ["cpuFixed", "containerColors", "swapChart", "usageChartUnit"],
	})

	return (
		<DropdownMenu>
			<DropdownMenuTrigger asChild>
				<Button aria-label={t`View`} variant="outline" size="icon" className="shrink-0">
					<Settings2Icon className="size-4 opacity-80" />
				</Button>
			</DropdownMenuTrigger>
			<DropdownMenuContent align="end" className="grid w-72 gap-4 p-3.5">
				<ViewOption
					label={<Trans context="Layout display options">Display</Trans>}
					value={displayMode}
					onChange={setDisplayMode}
					options={[
						{ value: "default", label: <Trans context="Default system layout option">Default</Trans> },
						{ value: "tabs", label: <Trans context="Tabs system layout option">Tabs</Trans> },
					]}
				/>
				{/* chart width only matters in the two-column xl layout */}
				<ViewOption
					className="hidden xl:block"
					label={<Trans>Chart width</Trans>}
					value={grid ? "grid" : "full"}
					onChange={(v) => setGrid(v === "grid")}
					options={[
						{ value: "grid", label: <Trans>Grid</Trans> },
						{ value: "full", label: <Trans>Full</Trans> },
					]}
				/>
				<ViewOption
					label={<Trans>CPU Y-axis scale</Trans>}
					value={cpuFixed ? "fixed" : "dynamic"}
					onChange={(v) => setCpuFixed(v === "fixed")}
					options={[
						{ value: "dynamic", label: <Trans>Dynamic</Trans> },
						{ value: "fixed", label: "0–100%" },
					]}
				/>
				<ViewOption
					label={<Trans>Memory and disk usage</Trans>}
					value={usageChartUnit ?? "bytes"}
					onChange={setUsageChartUnit}
					options={[
						{ value: "bytes", label: <Trans context="Usage chart option: absolute sizes">Size</Trans> },
						{ value: "percent", label: <Trans context="Usage chart option: percent of total">Percent</Trans> },
					]}
				/>
				<ViewOption
					label={<Trans>Container colors</Trans>}
					value={containerColors ?? "usage"}
					onChange={setContainerColors}
					options={[
						{ value: "usage", label: <Trans context="Container colors option: ranked by usage">By usage</Trans> },
						{
							value: "consistent",
							label: <Trans context="Container colors option: same color in every chart">Consistent</Trans>,
						},
					]}
				/>
				<ViewOption
					label={<Trans>Swap chart</Trans>}
					value={swapChart ?? "used"}
					onChange={setSwapChart}
					options={[
						{ value: "used", label: <Trans context="Swap chart option: only when swap was used">When used</Trans> },
						{ value: "always", label: <Trans context="Swap chart option: whenever swap is configured">Always</Trans> },
					]}
				/>
				<ViewOption
					label={<Trans>Mouseover sync</Trans>}
					value={chartSync}
					onChange={setChartSync}
					options={[
						{ value: "off", label: <Trans>Off</Trans> },
						{ value: "crosshair", label: <Trans context="Sync charts option: vertical line only">Line</Trans> },
						{ value: "tooltip", label: <Trans context="Sync charts option: vertical line and tooltip">Tooltip</Trans> },
					]}
				/>
			</DropdownMenuContent>
		</DropdownMenu>
	)
}
