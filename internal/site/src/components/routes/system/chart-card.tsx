import { t } from "@lingui/core/macro"
import { Trans, useLingui } from "@lingui/react/macro"
import { useStore } from "@nanostores/react"
import { ContainerIcon, ListFilterIcon, XIcon } from "lucide-react"
import React, { type JSX, memo, useCallback, useEffect, useId, useMemo, useState } from "react"
import { MultiSelect, type MultiSelectOption } from "@/components/ui/multi-select"
import {
	$containerSelection,
	$containerStackFilter,
	$containerStacks,
	$maxValues,
	type $proxmoxFilter,
} from "@/lib/stores"
import { filterByStacks } from "@/lib/container-stacks"
import { useIntersectionObserver } from "@/lib/use-intersection-observer"
import { cn } from "@/lib/utils"
import Spinner from "../../spinner"
import { Button } from "../../ui/button"
import { Card, CardDescription, CardHeader, CardTitle } from "../../ui/card"
import { ChartAverage, ChartMax } from "../../ui/icons"
import type { ChartConfig } from "../../ui/chart"
import { Input } from "../../ui/input"
import { Select, SelectContent, SelectItem, SelectTrigger, SelectValue } from "../../ui/select"

export function FilterBar({ store }: { store: typeof $proxmoxFilter }) {
	const storeValue = useStore(store)
	const [inputValue, setInputValue] = useState(storeValue)
	const { t } = useLingui()

	useEffect(() => {
		setInputValue(storeValue)
	}, [storeValue])

	useEffect(() => {
		if (inputValue === storeValue) {
			return
		}
		const handle = window.setTimeout(() => store.set(inputValue), 80)
		return () => clearTimeout(handle)
	}, [inputValue, storeValue, store])

	const handleChange = useCallback((e: React.ChangeEvent<HTMLInputElement>) => {
		const value = e.target.value
		setInputValue(value)
	}, [])

	const handleClear = useCallback(() => {
		setInputValue("")
		store.set("")
	}, [store])

	return (
		<>
			<Input
				placeholder={t`Filter...`}
				className="ps-4 pe-8 w-full sm:w-44"
				onChange={handleChange}
				value={inputValue}
			/>
			{inputValue && (
				<Button
					type="button"
					variant="ghost"
					size="icon"
					aria-label="Clear"
					className="absolute right-1 top-1/2 -translate-y-1/2 h-7 w-7 text-gray-500 hover:text-gray-900 dark:text-gray-400 dark:hover:text-gray-100"
					onClick={handleClear}
				>
					<XIcon className="h-4 w-4" />
				</Button>
			)}
		</>
	)
}

/** Container multiselect shared by all container charts. Only offers containers in the selected stacks. */
export function ContainerSelect({ names, className }: { names: string[]; className?: string }) {
	const containerSelection = useStore($containerSelection)
	const stackFilter = useStore($containerStackFilter)
	const stacks = useStore($containerStacks)
	const { t } = useLingui()
	const id = useId()

	const { available, selection, options } = useMemo(() => {
		const available = filterByStacks(names, stackFilter, stacks)
		const selection = filterByStacks(containerSelection, stackFilter, stacks)
		// keep selected containers that are missing from the current data so they can be deselected
		const options = Array.from(new Set([...available, ...selection]))
			.sort((a, b) => a.localeCompare(b))
			.map((name) => ({ id: name, label: name }))
		return { available, selection, options }
	}, [names, containerSelection, stackFilter, stacks])

	return (
		<MultiSelect
			id={id}
			options={options}
			selectedIds={new Set(selection)}
			onChange={(ids) => {
				// store "everything" as no selection, so containers that start later are shown too
				const allSelected = available.every((name) => ids.has(name))
				$containerSelection.set(allSelected ? [] : Array.from(ids))
			}}
			className={cn("sm:w-44", className)}
			contentClassName="min-w-64"
			align="end"
			icon={ContainerIcon}
			selectedLabel={(count) => t`${count} of ${options.length}`}
			placeholder={t`All containers`}
			searchPlaceholder={t`Search containers`}
			emptyText={<Trans>No containers found.</Trans>}
		/>
	)
}

/** Docker stack multiselect shared by all container charts */
function StackSelect({ options }: { options: MultiSelectOption[] }) {
	const stackFilter = useStore($containerStackFilter)
	const { t } = useLingui()
	const id = useId()

	return (
		<MultiSelect
			id={id}
			options={options}
			selectedIds={stackFilter}
			onChange={(ids) => $containerStackFilter.set(ids)}
			className="sm:w-40"
			contentClassName="min-w-64"
			align="end"
			icon={ListFilterIcon}
			selectedLabel={(count) => t`${count} of ${options.length}`}
			placeholder={t({ message: "All stacks", context: "Docker stack" })}
			searchPlaceholder={t({ message: "Search stacks", context: "Docker stack" })}
			emptyText={<Trans context="Docker stack">No stacks found.</Trans>}
		/>
	)
}

/**
 * Container select for container charts, with a stack select when the chart has containers in stacks.
 * Only stacks with a series in the chart are offered, so removed containers don't add empty stacks.
 * Charts using their own filter store (e.g. Proxmox guests) get a text filter instead.
 */
export function ContainerFilterBar({
	chartConfig,
	store,
}: {
	chartConfig: ChartConfig
	store?: typeof $proxmoxFilter
}) {
	const stackFilter = useStore($containerStackFilter)
	const containerStacks = useStore($containerStacks)
	const showStacks = !store
	const names = useMemo(() => Object.keys(chartConfig), [chartConfig])
	const options = useMemo(() => {
		if (!showStacks) {
			return []
		}
		const stacks = new Set(stackFilter)
		for (const name in chartConfig) {
			const stack = containerStacks[name]
			if (stack) {
				stacks.add(stack)
			}
		}
		return [...stacks].sort((a, b) => a.localeCompare(b)).map((stack) => ({ id: stack, label: stack }))
	}, [chartConfig, containerStacks, stackFilter, showStacks])

	if (store) {
		return (
			<div className="relative">
				<FilterBar store={store} />
			</div>
		)
	}

	if (!options.length) {
		return <ContainerSelect names={names} />
	}

	return (
		<div className="flex flex-col sm:flex-row gap-2">
			<StackSelect options={options} />
			<ContainerSelect names={names} />
		</div>
	)
}

export const SelectAvgMax = memo(({ max }: { max: boolean }) => {
	const Icon = max ? ChartMax : ChartAverage
	return (
		<Select value={max ? "max" : "avg"} onValueChange={(e) => $maxValues.set(e === "max")}>
			<SelectTrigger className="relative ps-10 pe-5 w-full sm:w-44">
				<Icon className="h-4 w-4 absolute start-4 top-1/2 -translate-y-1/2 opacity-85" />
				<SelectValue />
			</SelectTrigger>
			<SelectContent>
				<SelectItem key="avg" value="avg">
					<Trans>Average</Trans>
				</SelectItem>
				<SelectItem key="max" value="max">
					<Trans comment="Chart select field. Please try to keep this short.">Max 1 min</Trans>
				</SelectItem>
			</SelectContent>
		</Select>
	)
})

export function ChartCard({
	title,
	description,
	children,
	grid,
	empty,
	cornerEl,
	legend,
	className,
}: {
	title: string
	description: React.ReactNode
	children: React.ReactNode
	grid?: boolean
	empty?: boolean
	cornerEl?: JSX.Element | null
	legend?: boolean
	className?: string
}) {
	const { isIntersecting, ref } = useIntersectionObserver()

	return (
		<Card
			className={cn(
				"px-3 py-5 sm:py-6 sm:px-6 odd:last-of-type:col-span-full min-h-full",
				{ "col-span-full": !grid },
				className
			)}
			ref={ref}
		>
			<CardHeader className="gap-1.5 relative p-0 mb-3 sm:mb-4">
				<CardTitle>{title}</CardTitle>
				<CardDescription>{description}</CardDescription>
				{cornerEl && <div className="grid sm:justify-end sm:absolute sm:top-0 sm:end-0 my-1 sm:my-0">{cornerEl}</div>}
			</CardHeader>
			<div className={cn("ps-0 -me-1 -ms-3.5 relative group", legend ? "h-54 md:h-56" : "h-48 md:h-52")}>
				{
					<Spinner
						msg={empty ? t`Waiting for enough records to display` : undefined}
						className="group-has-[.opacity-100]:invisible duration-100"
					/>
				}
				{isIntersecting && children}
			</div>
		</Card>
	)
}
