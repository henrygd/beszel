import { type ReactNode, useCallback, useEffect, useRef, useState } from "react"
import { Trans, useLingui } from "@lingui/react/macro"
import { useStore } from "@nanostores/react"
import { pb } from "@/lib/api"
import {
	Dialog,
	DialogContent,
	DialogDescription,
	DialogFooter,
	DialogHeader,
	DialogTitle,
} from "@/components/ui/dialog"
import {
	DropdownMenu,
	DropdownMenuCheckboxItem,
	DropdownMenuContent,
	DropdownMenuItem,
	DropdownMenuTrigger,
} from "@/components/ui/dropdown-menu"
import { Sheet, SheetContent, SheetDescription, SheetFooter, SheetHeader, SheetTitle } from "@/components/ui/sheet"
import { Button } from "@/components/ui/button"
import { Switch } from "@/components/ui/switch"
import { Input } from "@/components/ui/input"
import { Label } from "@/components/ui/label"
import { Select, SelectContent, SelectItem, SelectTrigger, SelectValue } from "@/components/ui/select"
import { Textarea } from "@/components/ui/textarea"
import { ChevronDownIcon, GlobeIcon, ListIcon, type LucideIcon, PlusIcon, SearchIcon, ServerIcon } from "lucide-react"
import { useToast } from "@/components/ui/use-toast"
import { $systems } from "@/lib/stores"
import { cn, supportsMonitorOptions, supportsNetworkMonitors } from "@/lib/utils"
import { formatMonitorFields, getMonitorLabel, isHttpsTarget, parseMonitorFields } from "@/lib/network-monitor-utils"
import type { NetworkMonitorRecord } from "@/types"
import type { ClientResponseError } from "pocketbase"
import * as v from "valibot"

type MonitorProtocol = "icmp" | "tcp" | "http" | "dns"

type MonitorValues = {
	system: string
	name: string
	target: string
	protocol: MonitorProtocol
	port: number
	server: string
	interval: string
	skipTlsVerify: boolean
	ipVersion: MonitorIPVersion
	statusCodes: string
}

type MonitorIPVersion = NetworkMonitorRecord["ipVersion"]

type NormalizedMonitorValues = Omit<MonitorValues, "system" | "interval"> & {
	interval: number
}

type BulkMonitorLineSource = Pick<NetworkMonitorRecord, "target" | "protocol" | "port" | "interval" | "server" | "name"> &
	Partial<Pick<NetworkMonitorRecord, "ipVersion">>

const defaultInterval = 30

const MonitorProtocolSchema = v.picklist(["icmp", "tcp", "http", "dns"])

const MonitorIntervalSchema = v.pipe(v.string(), v.toNumber(), v.minValue(1), v.maxValue(3600))

// Comma-separated status codes and ranges, such as "200-299,401". Empty uses the default.
const MonitorStatusCodesSchema = v.pipe(
	v.string(),
	v.transform((input) => input.replace(/\s+/g, "")),
	v.regex(
		/^([1-5]\d{2}(-[1-5]\d{2})?(,[1-5]\d{2}(-[1-5]\d{2})?)*)?$/,
		"Status codes must be codes or ranges like 200-299,401"
	)
)

// Both the single-monitor form and the bulk importer flow through this schema so
// defaults and HTTP target normalization stay in one place.
const NormalizedMonitorValuesSchema = v.pipe(
	v.object({
		name: v.pipe(v.string(), v.trim(), v.maxLength(100, "Name must be 100 characters or less")),
		target: v.pipe(v.string(), v.trim(), v.nonEmpty("target is required")),
		protocol: MonitorProtocolSchema,
		port: v.number(),
		server: v.pipe(v.string(), v.trim()),
		interval: MonitorIntervalSchema,
		skipTlsVerify: v.boolean(),
		ipVersion: v.picklist([0, 4, 6]),
		statusCodes: MonitorStatusCodesSchema,
	}),
	v.transform((input): NormalizedMonitorValues => {
		let { protocol, port } = input
		let httpTarget = input.target
		if (protocol === "icmp" || protocol === "http" || protocol === "dns") {
			if (protocol === "http") {
				httpTarget = normalizeHttpTarget(input.target, port)
			}
			port = 0
		} else if (protocol === "tcp" && !port) {
			port = 443
		}
		return {
			name: input.name,
			// HTTP monitors may be entered as bare hostnames, so normalize them to a
			// scheme-bearing URL before the payload is sent to PocketBase.
			target: protocol === "http" ? httpTarget : input.target,
			protocol,
			port,
			// Only DNS monitors use a custom server; clear it for other protocols.
			server: protocol === "dns" ? input.server : "",
			interval: input.interval,
			// Only HTTPS targets use TLS; clear it for everything else.
			skipTlsVerify: protocol === "http" && isHttpsTarget(httpTarget) && input.skipTlsVerify,
			ipVersion: input.ipVersion,
			// Only HTTP monitors check status codes; clear them for other protocols.
			statusCodes: protocol === "http" ? input.statusCodes : "",
		}
	}),
	v.forward(
		v.check((input) => {
			if (input.protocol === "icmp" || input.protocol === "http" || input.protocol === "dns") {
				return input.port === 0
			}

			return Number.isInteger(input.port) && input.port >= 1 && input.port <= 65535
		}, "Port must be between 1 and 65535"),
		["port"]
	),
	// Resolving an IP literal returns it without querying anything, so the check would measure nothing.
	v.forward(
		v.check(
			(input) => input.protocol !== "dns" || !isIpAddress(input.target),
			"DNS target must be a domain name; put the resolver's IP in DNS Server"
		),
		["target"]
	)
)

function isIpAddress(value: string) {
	// Hostnames never contain ":", so any colon means an IPv6 literal (optionally bracketed).
	return /^(\d{1,3}\.){3}\d{1,3}$/.test(value) || value.includes(":")
}

// Bulk parsing only trims raw CSV fields. Inference, defaults, and protocol-
// specific validation still go through the shared normalization schema above.
const BulkMonitorSchema = v.object({
	target: v.pipe(v.string(), v.trim(), v.nonEmpty("target is required")),
	protocol: v.optional(v.pipe(v.string(), v.trim())),
	port: v.optional(v.pipe(v.string(), v.trim())),
	interval: v.optional(v.pipe(v.string(), v.trim())),
	server: v.optional(v.pipe(v.string(), v.trim())),
	ipVersion: v.optional(
		v.pipe(
			v.string(),
			v.trim(),
			v.toLowerCase(),
			v.picklist(["", "auto", "4", "6", "ipv4", "ipv6"], "IP version must be ipv4, ipv6 or auto")
		)
	),
	name: v.optional(v.pipe(v.string(), v.trim())),
})

export function normalizeHttpTarget(target: string, port = 0) {
	const useExplicitPort = port > 0 && port !== 80 && port !== 443
	const scheme = port === 80 ? "http" : "https"
	const urlTarget = /^https?:\/\//i.test(target) ? target : `${scheme}://${target}`
	const hasOriginOnlyTarget = /^https?:\/\/[^/?#]+$/i.test(urlTarget)

	let parsedUrl: URL
	try {
		parsedUrl = new URL(urlTarget)
	} catch {
		return urlTarget
	}

	if (!parsedUrl.port && useExplicitPort) {
		parsedUrl.port = `${port}`
	}

	// avoid converting "http://localhost:8090" to "http://localhost:8090/" - keep the original formatting if the URL is just an origin
	if (hasOriginOnlyTarget && parsedUrl.pathname === "/" && !parsedUrl.search && !parsedUrl.hash) {
		return parsedUrl.toString().slice(0, -1)
	}

	return parsedUrl.toString()
}

function trimTrailingEmptyFields(fields: string[]) {
	let lastValueIndex = fields.length - 1
	while (lastValueIndex > 0 && !fields[lastValueIndex]) {
		lastValueIndex--
	}
	return fields.slice(0, lastValueIndex + 1)
}

function buildMonitorPayload(values: MonitorValues, enabled = true) {
	const normalizedValues = v.safeParse(NormalizedMonitorValuesSchema, values)
	if (!normalizedValues.success) {
		throw new Error(normalizedValues.issues[0]?.message || "Invalid monitor")
	}

	const payload = {
		system: values.system,
		enabled,
		...normalizedValues.output,
	}

	return payload
}

type MonitorIdentity = Pick<MonitorValues, "system" | "target" | "protocol" | "port" | "server" | "ipVersion">
function getMonitorIdentityKey({ system, target, protocol, port, server, ipVersion }: MonitorIdentity) {
	return `${system}${target}${protocol}${port}${protocol === "dns" ? server : ""}${ipVersion ? `/v${ipVersion}` : ""}`
}

function parseBulkMonitorLine(line: string, lineNumber: number, system: string) {
	let fields: string[]
	try {
		fields = parseMonitorFields(line)
	} catch (err) {
		throw new Error(`Line ${lineNumber}: ${err instanceof Error ? err.message : "invalid monitor entry"}`)
	}
	const [
		rawTarget = "",
		rawProtocol = "",
		rawPort = "",
		rawInterval = "",
		rawServer = "",
		rawIpVersion = "",
		rawName = "",
	] = fields
	const parsed = v.safeParse(BulkMonitorSchema, {
		target: rawTarget,
		protocol: rawProtocol,
		port: rawPort,
		interval: rawInterval,
		server: rawServer,
		ipVersion: rawIpVersion,
		name: rawName,
	})
	if (!parsed.success) {
		throw new Error(`Line ${lineNumber}: ${parsed.issues[0]?.message || "invalid monitor entry"}`)
	}
	const protocol = (parsed.output.protocol?.toLowerCase() ||
		(/^https?:\/\//i.test(parsed.output.target) ? "http" : "icmp")) as MonitorProtocol

	return buildMonitorPayload({
		system,
		name: parsed.output.name || "",
		target: parsed.output.target,
		protocol,
		port: parsed.output.port ? Number(parsed.output.port) : 0,
		server: parsed.output.server || "",
		interval: parsed.output.interval || `${defaultInterval}`,
		skipTlsVerify: false,
		ipVersion: parseBulkIpVersion(parsed.output.ipVersion),
		statusCodes: "",
	})
}

// Accepts ipv4/ipv6 as well as 4/6, so lines copied from the table round-trip.
function parseBulkIpVersion(value = ""): MonitorIPVersion {
	const version = value.replace("ipv", "")
	return version === "4" ? 4 : version === "6" ? 6 : 0
}

export function formatBulkMonitorLine(monitor: BulkMonitorLineSource) {
	const port = monitor.protocol !== "tcp" || monitor.port === 443 ? "" : `${monitor.port}`
	const interval = monitor.interval === defaultInterval ? "" : `${monitor.interval}`
	const server = monitor.protocol !== "dns" ? "" : monitor.server
	const ipVersion = monitor.ipVersion ? `ipv${monitor.ipVersion}` : ""
	return formatMonitorFields(
		trimTrailingEmptyFields([monitor.target, monitor.protocol, port, interval, server, ipVersion, monitor.name ?? ""])
	)
}

export function SystemMultiSelect({
	id,
	selectedSystemIds,
	onChange,
	disabled,
	className,
	systemIds,
	placeholder,
	canSelectMore,
}: {
	id: string
	selectedSystemIds: Set<string>
	onChange: (ids: Set<string>) => void
	disabled?: boolean
	className?: string
	/** Limit the options to these systems. Defaults to all systems that support network monitors. */
	systemIds?: string[]
	placeholder?: string
	canSelectMore?: boolean
}) {
	const systems = useStore($systems)
	const { t } = useLingui()
	const options = systems
		.filter((system) => (systemIds ? systemIds.includes(system.id) : supportsNetworkMonitors(system)))
		.map((system) => ({ id: system.id, label: system.name }))
	return (
		<MultiSelect
			id={id}
			options={options}
			selectedIds={selectedSystemIds}
			onChange={onChange}
			disabled={disabled}
			className={className}
			icon={ServerIcon}
			canSelectMore={canSelectMore}
			placeholder={placeholder ?? t`Select systems`}
			searchPlaceholder={t`Search systems`}
			emptyText={<Trans>No systems found.</Trans>}
		/>
	)
}

/** Pick monitors by target, e.g. other targets on the same system to compare against. */
export function MonitorMultiSelect({
	id,
	monitors,
	selectedMonitorIds,
	onChange,
	disabled,
	className,
	placeholder,
	canSelectMore,
}: {
	id: string
	monitors: NetworkMonitorRecord[]
	selectedMonitorIds: Set<string>
	onChange: (ids: Set<string>) => void
	disabled?: boolean
	className?: string
	placeholder?: string
	canSelectMore?: boolean
}) {
	const { t } = useLingui()
	const labelCounts = new Map<string, number>()
	for (const monitor of monitors) {
		const label = getMonitorLabel(monitor)
		labelCounts.set(label, (labelCounts.get(label) ?? 0) + 1)
	}
	const options = monitors
		.map((monitor) => {
			let label = getMonitorLabel(monitor)
			// Show the URL scheme when it's all that tells http and https monitors apart.
			if (!monitor.name && monitor.protocol === "http" && (labelCounts.get(label) ?? 0) > 1) label = monitor.target
			return { id: monitor.id, label, server: monitor.server }
		})
		.sort((a, b) => a.label.localeCompare(b.label))
	return (
		<MultiSelect
			id={id}
			options={options}
			selectedIds={selectedMonitorIds}
			onChange={onChange}
			disabled={disabled}
			className={cn("ps-9.5", className)}
			icon={GlobeIcon}
			canSelectMore={canSelectMore}
			placeholder={placeholder ?? t`Select targets`}
			searchPlaceholder={t`Search targets`}
			emptyText={<Trans>No targets found.</Trans>}
			renderOption={(option) => (
				<>
					<span className="truncate">{option.label}</span>
					{option.server && <span className="ms-auto shrink-0 text-xs text-muted-foreground">{option.server}</span>}
				</>
			)}
		/>
	)
}

type MultiSelectOption = { id: string; label: string }

export function MultiSelect<T extends MultiSelectOption>({
	id,
	options,
	selectedIds,
	onChange,
	disabled,
	className,
	icon: Icon,
	placeholder,
	searchPlaceholder,
	emptyText,
	renderOption = (option) => <span className="truncate">{option.label}</span>,
	canSelectMore = true,
}: {
	id: string
	options: T[]
	selectedIds: Set<string>
	onChange: (ids: Set<string>) => void
	disabled?: boolean
	className?: string
	icon: LucideIcon
	placeholder: string
	searchPlaceholder: string
	emptyText: ReactNode
	renderOption?: (option: T) => ReactNode
	/** False once the selection is full; only already selected options can then be toggled. */
	canSelectMore?: boolean
}) {
	const { t } = useLingui()
	const [search, setSearch] = useState("")
	const searchRef = useRef<HTMLInputElement>(null)
	const focusSearchOnMount = useCallback((node: HTMLInputElement | null) => {
		searchRef.current = node
		if (!node) return
		// Focus after the menu has completed its own initial focus handling.
		const frame = requestAnimationFrame(() => node.focus())
		return () => cancelAnimationFrame(frame)
	}, [])
	const contentRef = useRef<HTMLDivElement>(null)
	const query = search.trim().toLocaleLowerCase()
	const filteredOptions = options.filter((option) => option.label.toLocaleLowerCase().includes(query))
	const allSelected = filteredOptions.every((option) => selectedIds.has(option.id))
	const anySelected = filteredOptions.some((option) => selectedIds.has(option.id))

	const selectFiltered = (selected: boolean) => {
		const next = new Set(selectedIds)
		for (const option of filteredOptions) {
			if (selected) next.add(option.id)
			else next.delete(option.id)
		}
		onChange(next)
	}
	return (
		<DropdownMenu onOpenChange={() => setSearch("")}>
			<DropdownMenuTrigger asChild>
				<Button
					id={id}
					disabled={disabled}
					type="button"
					variant="outline"
					className={cn("relative w-full min-w-0 ps-10 pe-10 justify-start font-normal text-start", className)}
				>
					<Icon className="size-4 absolute start-4 top-1/2 -translate-y-1/2 opacity-85" />
					<span className="truncate">
						{selectedIds.size === 0
							? placeholder
							: selectedIds.size === 1
								? options.find((option) => selectedIds.has(option.id))?.label
								: t`${selectedIds.size} selected`}
					</span>
					<ChevronDownIcon className="size-4 absolute end-4 top-1/2 -translate-y-1/2 opacity-50" />
				</Button>
			</DropdownMenuTrigger>
			<DropdownMenuContent
				ref={contentRef}
				onKeyDown={(event) => {
					if (event.key === "Tab") {
						event.preventDefault()
						searchRef.current?.focus()
					}
				}}
				align="start"
				className="w-[var(--radix-dropdown-menu-trigger-width)] min-w-56 max-h-[min(20rem,var(--radix-dropdown-menu-content-available-height))] flex flex-col overflow-hidden"
			>
				<div className="shrink-0 border-b mb-1">
					<div className="flex items-center gap-2 px-2.5">
						<SearchIcon aria-hidden="true" className="size-4 shrink-0 text-muted-foreground" />
						<Input
							ref={focusSearchOnMount}
							value={search}
							onChange={(event) => setSearch(event.target.value)}
							placeholder={searchPlaceholder}
							aria-label={searchPlaceholder}
							className="h-10 min-w-0 rounded-none border-0 bg-transparent px-0 shadow-none focus-visible:ring-0 focus-visible:ring-offset-0"
							onKeyDown={(event) => {
								if (event.key === "Escape") return
								// Keep menu typeahead and form submission from consuming search input.
								event.stopPropagation()
								if (event.key === "Enter") event.preventDefault()
								if (event.key === "ArrowDown" || event.key === "ArrowUp" || event.key === "Tab") {
									event.preventDefault()
									const items = contentRef.current?.querySelectorAll<HTMLElement>(
										'[role^="menuitem"]:not([data-disabled])'
									)
									const index = event.key === "ArrowUp" || event.shiftKey ? (items?.length ?? 1) - 1 : 0
									items?.[index]?.focus()
								}
							}}
						/>
					</div>
					<div className="flex flex-wrap items-center justify-between gap-x-3 gap-y-1 px-1 pb-1">
						<div className="flex items-center">
							<DropdownMenuItem
								className="px-1.5 py-1 text-xs text-muted-foreground"
								disabled={!filteredOptions.length || allSelected || !canSelectMore}
								onSelect={(event) => {
									event.preventDefault()
									selectFiltered(true)
								}}
							>
								{query ? <Trans>Select matches</Trans> : <Trans>Select all</Trans>}
							</DropdownMenuItem>
							<span aria-hidden="true" className="text-xs text-muted-foreground/50">
								·
							</span>
							<DropdownMenuItem
								className="px-1.5 py-1 text-xs text-muted-foreground"
								disabled={!anySelected}
								onSelect={(event) => {
									event.preventDefault()
									selectFiltered(false)
								}}
							>
								{query ? <Trans>Clear matches</Trans> : <Trans>Clear all</Trans>}
							</DropdownMenuItem>
						</div>
						<span className="px-1.5 text-xs tabular-nums text-muted-foreground">{t`${selectedIds.size} selected`}</span>
					</div>
				</div>
				<div className="min-h-0 overflow-y-auto">
					{filteredOptions.length === 0 && (
						<output className="block px-2.5 py-3 text-sm text-muted-foreground">{emptyText}</output>
					)}
					{filteredOptions.map((option) => (
						<DropdownMenuCheckboxItem
							key={option.id}
							checked={selectedIds.has(option.id)}
							disabled={!canSelectMore && !selectedIds.has(option.id)}
							onSelect={(event) => event.preventDefault()}
							onCheckedChange={(checked) => {
								const next = new Set(selectedIds)
								if (checked) next.add(option.id)
								else next.delete(option.id)
								onChange(next)
							}}
							className="group min-w-0 gap-2.5 py-2 ps-2.5"
							indicatorClassName="static size-4 shrink-0 rounded border border-input group-data-[state=checked]:border-primary group-data-[state=checked]:bg-primary group-data-[state=checked]:text-primary-foreground [&_svg]:size-3"
						>
							{renderOption(option)}
						</DropdownMenuCheckboxItem>
					))}
				</div>
			</DropdownMenuContent>
		</DropdownMenu>
	)
}

export function AddMonitorDialog({ systemId, monitors }: { systemId?: string; monitors: NetworkMonitorRecord[] }) {
	const [open, setOpen] = useState(false)
	const [bulkOpen, setBulkOpen] = useState(false)
	const [bulkInput, setBulkInput] = useState("")
	const [bulkLoading, setBulkLoading] = useState(false)
	const [bulkSelectedSystemIds, setBulkSelectedSystemIds] = useState<Set<string>>(new Set())
	const bulkFormRef = useRef<HTMLFormElement>(null)
	const { toast } = useToast()
	const { t } = useLingui()
	const systems = useStore($systems)
	const hasEligibleSystems = systemId ? true : systems.some(supportsNetworkMonitors)

	const resetBulkForm = () => {
		setBulkInput("")
	}

	const openBulkAdd = (selectedSystemIds?: Set<string>) => {
		if (!systemId && selectedSystemIds) {
			setBulkSelectedSystemIds(new Set(selectedSystemIds))
		}
		setOpen(false)
		setBulkOpen(true)
	}

	const openAdd = () => {
		setBulkOpen(false)
		setOpen(true)
	}

	async function handleBulkSubmit(e: React.FormEvent) {
		e.preventDefault()
		setBulkLoading(true)
		let closedForSubmit = false

		try {
			const targetSystems = systemId ? [systemId] : Array.from(bulkSelectedSystemIds)
			if (!targetSystems.length) {
				throw new Error("Select at least one system.")
			}
			const rawLines = bulkInput.split(/\r?\n/).filter((line) => line.trim())
			if (!rawLines.length) {
				throw new Error("Enter at least one monitor.")
			}

			let totalCreated = 0
			closedForSubmit = true

			// Check every system before creating anything, so a name conflict doesn't leave a partial import.
			const newPayloadsBySystem = targetSystems.map((system) => {
				const payloads = rawLines.map((line, index) => parseBulkMonitorLine(line, index + 1, system))
				const systemMonitors = monitors.filter((monitor) => monitor.system === system)
				const existingMonitorKeys = new Set(systemMonitors.map((monitor) => getMonitorIdentityKey(monitor)))
				const usedNames = new Set(systemMonitors.map((monitor) => monitor.name).filter(Boolean))
				const newPayloads: typeof payloads = []

				const systemRecord = systems.find((s) => s.id === system)
				if (systemRecord && !supportsMonitorOptions(systemRecord) && payloads.some((payload) => payload.ipVersion)) {
					throw new Error(`The agent on ${systemRecord.name} must be updated to use an IP version.`)
				}

				for (const payload of payloads) {
					const monitorKey = getMonitorIdentityKey(payload)
					if (existingMonitorKeys.has(monitorKey)) {
						continue
					}
					if (payload.name) {
						if (usedNames.has(payload.name)) {
							const systemName = systems.find((s) => s.id === system)?.name ?? system
							throw new Error(`Name "${payload.name}" is already used on ${systemName}.`)
						}
						usedNames.add(payload.name)
					}
					existingMonitorKeys.add(monitorKey)
					newPayloads.push(payload)
				}
				return newPayloads
			})

			for (const newPayloads of newPayloadsBySystem) {
				if (!newPayloads.length) continue

				let batch = pb.createBatch()
				let inBatch = 0
				for (const payload of newPayloads) {
					batch.collection("network_monitors").create(payload)
					inBatch++
					if (inBatch > 20) {
						await batch.send()
						batch = pb.createBatch()
						inBatch = 0
					}
				}
				if (inBatch) {
					await batch.send()
				}
				totalCreated += newPayloads.length
			}

			if (!totalCreated) {
				throw new Error("No new monitors. All entries already exist.")
			}

			resetBulkForm()
			toast({ title: t`Monitors created`, description: `${totalCreated} monitor(s) added.` })
		} catch (err: unknown) {
			if (closedForSubmit) {
				setBulkOpen(true)
			}
			toast({ variant: "destructive", title: t`Error`, description: (err as Error)?.message })
		} finally {
			setBulkLoading(false)
		}
	}

	return (
		<>
			<div className="flex gap-0 rounded-lg">
				<Button variant="outline" onClick={openAdd} className="rounded-e-none grow" disabled={!hasEligibleSystems}>
					<PlusIcon className="size-4 me-1" />
					<span className="sm:hidden">
						<Trans>Add</Trans>
					</span>
					<span className="hidden sm:inline">
						<Trans>Add {{ foo: t`Monitor` }}</Trans>
					</span>
				</Button>
				<div className="w-px h-full bg-muted"></div>
				<DropdownMenu>
					<DropdownMenuTrigger asChild>
						<Button
							variant="outline"
							className="px-2 rounded-s-none border-s-0"
							aria-label={`More actions`}
							disabled={!hasEligibleSystems}
						>
							<ChevronDownIcon className="size-4" />
						</Button>
					</DropdownMenuTrigger>
					<DropdownMenuContent align="end">
						<DropdownMenuItem onClick={() => openBulkAdd()}>
							<ListIcon className="size-4 me-2" />
							<Trans>Bulk Add</Trans>
						</DropdownMenuItem>
					</DropdownMenuContent>
				</DropdownMenu>
			</div>
			<Dialog
				open={open}
				onOpenChange={(nextOpen) => {
					setOpen(nextOpen)
				}}
			>
				<MonitorDialogContent open={open} setOpen={setOpen} systemId={systemId} onOpenBulkAdd={openBulkAdd} />
			</Dialog>

			<Sheet
				open={bulkOpen}
				onOpenChange={(nextOpen) => {
					setBulkOpen(nextOpen)
					if (!nextOpen) {
						resetBulkForm()
					}
				}}
			>
				<SheetContent className="w-full sm:max-w-xl gap-0">
					<SheetHeader className="border-b">
						<SheetTitle>
							<Trans>Bulk Add {{ foo: t`Network Monitors` }}</Trans>
						</SheetTitle>
						<SheetDescription>
							<Trans>target[,protocol[,port[,interval[,server[,ipv4|ipv6[,name]]]]]]</Trans>
						</SheetDescription>
					</SheetHeader>
					<form ref={bulkFormRef} onSubmit={handleBulkSubmit} className="flex h-full flex-col overflow-hidden">
						<div className="flex-1 flex flex-col space-y-4 overflow-auto p-4">
							{!systemId && (
								<div className="grid gap-2">
									<Label htmlFor="bulk-monitor-systems" className="sr-only">
										<Trans>Systems</Trans>
									</Label>
									<SystemMultiSelect
										id="bulk-monitor-systems"
										selectedSystemIds={bulkSelectedSystemIds}
										onChange={setBulkSelectedSystemIds}
										disabled={bulkLoading}
										className="bg-card"
									/>
								</div>
							)}
							<div className="grow flex flex-col gap-2">
								<Label htmlFor="bulk-monitors" className="sr-only">
									Entries
								</Label>
								<Textarea
									id="bulk-monitors"
									value={bulkInput}
									onChange={(e) => setBulkInput(e.target.value)}
									onKeyDown={(e) => {
										if (e.key === "Enter" && (e.ctrlKey || e.metaKey)) {
											e.preventDefault()
											bulkFormRef.current?.requestSubmit()
										}
									}}
									className="font-mono grow text-sm bg-card"
									placeholder={[
										"1.1.1.1",
										"example.com,tcp",
										"https://example.com,http,,60",
										"example.com,dns,,,1.1.1.1",
										"example.com,icmp,,,,ipv6",
										"10.0.0.1,tcp,22,,,,Router SSH",
									].join("\n")}
									required
								/>
								<p className="text-xs text-muted-foreground">
									<Trans>target[,protocol[,port[,interval[,server[,ipv4|ipv6[,name]]]]]]</Trans>
								</p>
							</div>
						</div>
						<SheetFooter className="border-t">
							<Button type="submit" disabled={bulkLoading || (!systemId && !bulkSelectedSystemIds.size)}>
								<Trans>Add {{ foo: t`Network Monitors` }}</Trans>
							</Button>
						</SheetFooter>
					</form>
				</SheetContent>
			</Sheet>
		</>
	)
}

export function EditMonitorDialog({
	open,
	setOpen,
	systemId,
	monitor,
}: {
	open: boolean
	setOpen: (open: boolean) => void
	systemId?: string
	monitor?: NetworkMonitorRecord
}) {
	const hasOpened = useRef(false)
	if (!monitor && !hasOpened.current) {
		return null
	}
	hasOpened.current = true
	return (
		<Dialog open={open} onOpenChange={setOpen}>
			<MonitorDialogContent open={open} setOpen={setOpen} systemId={systemId} monitor={monitor} />
		</Dialog>
	)
}

/** Add-monitor dialog for one system, opened from elsewhere (e.g. the system actions menu). */
export function SystemAddMonitorDialog({
	systemId,
	open,
	setOpen,
}: {
	systemId: string
	open: boolean
	setOpen: (open: boolean) => void
}) {
	return (
		<Dialog open={open} onOpenChange={setOpen}>
			<MonitorDialogContent open={open} setOpen={setOpen} systemId={systemId} />
		</Dialog>
	)
}

function MonitorDialogContent({
	open,
	setOpen,
	systemId,
	monitor,
	onOpenBulkAdd,
}: {
	open: boolean
	setOpen: (open: boolean) => void
	systemId?: string
	monitor?: NetworkMonitorRecord
	onOpenBulkAdd?: (selectedSystemIds: Set<string>) => void
}) {
	const [protocol, setProtocol] = useState<MonitorProtocol>(monitor?.protocol ?? "icmp")
	const [name, setName] = useState(monitor?.name ?? "")
	const [target, setTarget] = useState(monitor?.target ?? "")
	const [port, setPort] = useState(monitor?.protocol === "tcp" && monitor.port ? String(monitor.port) : "")
	const [server, setServer] = useState(monitor?.protocol === "dns" ? (monitor.server ?? "") : "")
	const [monitorInterval, setMonitorInterval] = useState(String(monitor?.interval ?? defaultInterval))
	const [skipTlsVerify, setSkipTlsVerify] = useState(monitor?.skipTlsVerify ?? false)
	const [ipVersion, setIpVersion] = useState<MonitorIPVersion>(monitor?.ipVersion ?? 0)
	const [statusCodes, setStatusCodes] = useState(monitor?.statusCodes ?? "")
	const [loading, setLoading] = useState(false)
	const [selectedSystemId, setSelectedSystemId] = useState(monitor?.system ?? "")
	const [selectedSystemIds, setSelectedSystemIds] = useState<Set<string>>(new Set())
	const systems = useStore($systems)
	const { toast } = useToast()
	const { t } = useLingui()
	const isEditing = !!monitor
	const dnsTargetIsIp = protocol === "dns" && isIpAddress(target.trim())
	// Bare hostnames are normalized to https, so they can also skip verification.
	const usesTls = protocol === "http" && !/^http:\/\//i.test(target.trim())

	// Older agents ignore the IP version and status codes, so hide the fields if any target system has one.
	const targetSystemIds = systemId ? [systemId] : isEditing ? [selectedSystemId] : Array.from(selectedSystemIds)
	const optionsSupported = systems.every((sys) => !targetSystemIds.includes(sys.id) || supportsMonitorOptions(sys))

	// When the dialog is opened, initialize form fields with monitor values (if editing) or defaults (if adding).
	useEffect(() => {
		if (!open) {
			return
		}

		setProtocol(monitor?.protocol ?? "icmp")
		setName(monitor?.name ?? "")
		setTarget(monitor?.target ?? "")
		setPort(monitor?.protocol === "tcp" && monitor.port ? String(monitor.port) : "")
		setServer(monitor?.protocol === "dns" ? (monitor.server ?? "") : "")
		setMonitorInterval(String(monitor?.interval ?? defaultInterval))
		setSkipTlsVerify(monitor?.skipTlsVerify ?? false)
		setIpVersion(monitor?.ipVersion ?? 0)
		setStatusCodes(monitor?.statusCodes ?? "")
		setSelectedSystemId(monitor?.system ?? "")
		setSelectedSystemIds(new Set())
		setLoading(false)
	}, [open, monitor])

	async function handleSubmit(e: React.FormEvent) {
		e.preventDefault()
		setLoading(true)

		const targetSystems = systemId ? [systemId] : monitor ? [selectedSystemId] : Array.from(selectedSystemIds)
		const remainingSystemIds = new Set(targetSystems)
		try {
			if (!targetSystems.length || !targetSystems[0]) throw new Error("Select at least one system.")
			const payload = buildMonitorPayload(
				{
					system: targetSystems[0],
					name,
					target,
					protocol,
					port: protocol === "tcp" ? Number(port) : 0,
					server: protocol === "dns" ? server.trim() : "",
					interval: monitorInterval,
					skipTlsVerify,
					ipVersion: optionsSupported ? ipVersion : 0,
					statusCodes: optionsSupported ? statusCodes : "",
				},
				monitor ? monitor.enabled : true
			)
			if (monitor) {
				// The stored target is part of the monitor ID. Keep its exact spelling when editing other fields.
				if (target === monitor.target && protocol === monitor.protocol) payload.target = monitor.target
				await pb.collection("network_monitors").update(monitor.id, payload)
			} else {
				for (const system of targetSystems) {
					await pb.collection("network_monitors").create({ ...payload, system })
					remainingSystemIds.delete(system)
				}
			}
			setOpen(false)
		} catch (err: unknown) {
			if (!monitor && !systemId) {
				// Retain only unfinished systems so retrying cannot duplicate successful creates.
				setSelectedSystemIds(remainingSystemIds)
			}
			const nameTaken = (err as ClientResponseError)?.response?.data?.name?.code === "validation_not_unique"
			toast({
				variant: "destructive",
				title: t`Error`,
				description: nameTaken ? t`A monitor with this name already exists on this system.` : (err as Error)?.message,
			})
		} finally {
			setLoading(false)
		}
	}

	return (
		<DialogContent className="max-w-md max-h-[calc(100dvh-20px)] overflow-y-auto">
			<DialogHeader>
				<DialogTitle>
					{isEditing ? (
						<Trans>Edit {{ foo: t`Network Monitor` }}</Trans>
					) : (
						<Trans>Add {{ foo: t`Network Monitor` }}</Trans>
					)}
				</DialogTitle>
				<DialogDescription>
					<Trans>Configure response monitoring from this agent.</Trans>
				</DialogDescription>
			</DialogHeader>
			<form onSubmit={handleSubmit} className="grid gap-4 tabular-nums">
				{!systemId && !isEditing && (
					<div className="grid gap-2">
						<Label htmlFor="monitor-systems">
							<Trans>Systems</Trans>
						</Label>
						<SystemMultiSelect
							id="monitor-systems"
							selectedSystemIds={selectedSystemIds}
							onChange={setSelectedSystemIds}
							disabled={loading}
						/>
					</div>
				)}
				{!systemId && isEditing && (
					<div className="grid gap-2">
						<Label>
							<Trans>System</Trans>
						</Label>
						<Select value={selectedSystemId} onValueChange={setSelectedSystemId} required>
							<SelectTrigger>
								<SelectValue placeholder={t`Select a system`} />
							</SelectTrigger>
							<SelectContent>
								{systems
									.filter((sys) => sys.id === monitor?.system || supportsNetworkMonitors(sys))
									.map((sys) => (
										<SelectItem key={sys.id} value={sys.id}>
											{sys.name}
										</SelectItem>
									))}
							</SelectContent>
						</Select>
					</div>
				)}
				<div className="grid gap-2">
					<Label htmlFor="monitor-name">
						<Trans>Name</Trans>
					</Label>
					<Input
						id="monitor-name"
						value={name}
						onChange={(e) => setName(e.target.value)}
						placeholder={t`Optional`}
						maxLength={100}
					/>
				</div>
				<div className="grid gap-2">
					<Label>
						<Trans>Protocol</Trans>
					</Label>

					<Select value={protocol} onValueChange={(value) => setProtocol(value as MonitorProtocol)}>
						<SelectTrigger>
							<SelectValue />
						</SelectTrigger>
						<SelectContent>
							<SelectItem value="icmp">ICMP</SelectItem>
							<SelectItem value="tcp">TCP</SelectItem>
							<SelectItem value="http">HTTP</SelectItem>
							<SelectItem value="dns">DNS</SelectItem>
						</SelectContent>
					</Select>
				</div>
				<div className="grid gap-2">
					<Label>
						<Trans>Target</Trans>
					</Label>
					<Input
						value={target}
						onChange={(e) => setTarget(e.target.value)}
						placeholder={protocol === "http" ? "http://localhost:8090" : protocol === "dns" ? "example.com" : "1.1.1.1"}
						aria-invalid={dnsTargetIsIp}
						required
					/>
					{dnsTargetIsIp && (
						<p className="text-xs text-destructive">
							<Trans>Enter a domain name to look up. Put the resolver's IP in DNS Server.</Trans>
						</p>
					)}
				</div>
				{protocol === "tcp" && (
					<div className="grid gap-2">
						<Label>
							<Trans>Port</Trans>
						</Label>
						<Input
							type="number"
							value={port}
							onChange={(e) => setPort(e.target.value)}
							placeholder="443"
							min={1}
							max={65535}
						/>
					</div>
				)}
				{protocol === "dns" && (
					<div className="grid gap-2">
						<Label>
							<Trans>DNS Server</Trans>
						</Label>
						<Input
							value={server}
							onChange={(e) => setServer(e.target.value)}
							placeholder="1.1.1.1"
						/>
						<p className="text-xs text-muted-foreground">
							<Trans>Optional. Defaults to the agent's system resolver.</Trans>
						</p>
					</div>
				)}
				{optionsSupported && (
					<div className="grid gap-2">
						<Label>
							<Trans>IP Version</Trans>
						</Label>
						<Select
							value={String(ipVersion)}
							onValueChange={(value) => setIpVersion(Number(value) as MonitorIPVersion)}
						>
							<SelectTrigger>
								<SelectValue />
							</SelectTrigger>
							<SelectContent>
								<SelectItem value="0">
									<Trans>Auto</Trans>
								</SelectItem>
								<SelectItem value="4">IPv4</SelectItem>
								<SelectItem value="6">IPv6</SelectItem>
							</SelectContent>
						</Select>
						{protocol === "dns" && ipVersion !== 0 && (
							<p className="text-xs text-muted-foreground">
								{ipVersion === 4 ? (
									<Trans>Checks that an A record exists.</Trans>
								) : (
									<Trans>Checks that an AAAA record exists.</Trans>
								)}
							</p>
						)}
					</div>
				)}
				<div className="grid gap-2">
					<Label>
						<Trans>Interval (seconds)</Trans>
					</Label>
					<Input
						type="number"
						value={monitorInterval}
						onChange={(e) => setMonitorInterval(e.target.value)}
						min={1}
						max={3600}
						required
					/>
				</div>
				{protocol === "http" && optionsSupported && (
					<div className="grid gap-2">
						<Label htmlFor="monitor-status-codes">
							<Trans>Accepted status codes</Trans>
						</Label>
						<Input
							id="monitor-status-codes"
							value={statusCodes}
							onChange={(e) => setStatusCodes(e.target.value)}
							placeholder="200-299,401"
						/>
						<p className="text-xs text-muted-foreground">
							<Trans>Optional. Defaults to any status code below 400.</Trans>
						</p>
					</div>
				)}
				{usesTls && (
					<label
						htmlFor="monitor-skip-tls-verify"
						className="flex items-center justify-between gap-4 cursor-pointer rounded-lg border border-muted-foreground/15 hover:border-muted-foreground/20 transition-colors duration-100 px-3.5 py-3"
					>
						<div className="grid gap-1 select-none">
							<span className="text-sm font-medium">
								<Trans>Ignore TLS certificate errors</Trans>
							</span>
							<span className="text-xs text-muted-foreground">
								<Trans>Use for self-signed certificates.</Trans>
							</span>
						</div>
						<Switch id="monitor-skip-tls-verify" checked={skipTlsVerify} onCheckedChange={setSkipTlsVerify} />
					</label>
				)}
				<DialogFooter>
					{!isEditing && onOpenBulkAdd && (
						<Button
							type="button"
							variant="outline"
							onClick={() => onOpenBulkAdd(selectedSystemIds)}
							disabled={loading}
							className="me-auto"
						>
							<ListIcon className="size-4 me-2" />
							<Trans>Bulk Add</Trans>
						</Button>
					)}
					<Button
						type="submit"
						disabled={
							loading || dnsTargetIsIp || (!systemId && (isEditing ? !selectedSystemId : !selectedSystemIds.size))
						}
					>
						{isEditing ? (
							<Trans>Save {{ foo: t`Monitor` }}</Trans>
						) : (
							<Trans>Add {{ foo: t`Monitor` }}</Trans>
						)}
					</Button>
				</DialogFooter>
			</form>
		</DialogContent>
	)
}
