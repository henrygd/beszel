import { t } from "@lingui/core/macro"
import { Trans } from "@lingui/react/macro"
import { getPagePath } from "@nanostores/router"
import { LoaderCircleIcon } from "lucide-react"
import { type ReactNode, type RefObject, useEffect, useState } from "react"
import { Alert, AlertDescription, AlertTitle } from "@/components/ui/alert"
import { pb } from "@/lib/api"
import { $allSystemsById } from "@/lib/stores"
import { decimalString, secondsToUptimeString } from "@/lib/utils"
import type { PveGuestRecord } from "@/types"
import { $router, Link } from "../router"
import { Separator } from "../ui/separator"
import { Sheet, SheetContent, SheetDescription, SheetHeader, SheetTitle } from "../ui/sheet"
import { formatGuestBytes, formatGuestMemory, GuestStatusBadge, guestTypeLabel } from "./proxmox-table-columns"

/** Proxmox VE API responses for a guest, from /api/beszel/proxmox/guest */
interface GuestDetails {
	type: "qemu" | "lxc"
	/** /nodes/{node}/{type}/{vmid}/status/current */
	status: Record<string, unknown> | null
	/** /nodes/{node}/{type}/{vmid}/config */
	config: Record<string, unknown> | null
	/** why config is missing, if the token isn't allowed to read it */
	configError?: string
}

/** Pressure stall (PSI) fields reported by Proxmox VE 9+ */
const pressureFields = [
	["pressurecpusome", "CPU some"],
	["pressurecpufull", "CPU full"],
	["pressureiosome", "I/O some"],
	["pressureiofull", "I/O full"],
	["pressurememorysome", "Memory some"],
	["pressurememoryfull", "Memory full"],
] as const

const num = (value: unknown) => (typeof value === "number" ? value : typeof value === "string" ? Number(value) : NaN)

function displayValue(value: unknown): string {
	if (value === null || value === undefined) return ""
	if (typeof value === "object") return JSON.stringify(value)
	return String(value)
}

export function GuestSheet({
	sheetOpen,
	setSheetOpen,
	activeGuest,
}: {
	sheetOpen: boolean
	setSheetOpen: (open: boolean) => void
	activeGuest: RefObject<PveGuestRecord | null>
}) {
	const guest = activeGuest.current
	const [details, setDetails] = useState<GuestDetails | null>(null)
	const [isLoading, setIsLoading] = useState(false)
	const [error, setError] = useState<string | null>(null)

	useEffect(() => {
		if (!sheetOpen || !guest) {
			return
		}
		let cancelled = false
		setDetails(null)
		setError(null)
		setIsLoading(true)
		pb.send<GuestDetails>("/api/beszel/proxmox/guest", {
			query: { system: guest.system, vmid: guest.vmid },
		})
			.then((res) => {
				if (!cancelled) setDetails(res)
			})
			.catch((err) => {
				if (!cancelled) setError(err?.message || t`Failed to load guest details`)
			})
			.finally(() => {
				if (!cancelled) setIsLoading(false)
			})
		return () => {
			cancelled = true
		}
	}, [sheetOpen, guest])

	if (!guest) return null

	const status = details?.status ?? {}
	const config = details?.config ?? {}
	const running = guest.status === "running"

	const renderRow = (key: string, label: ReactNode, value?: ReactNode) => {
		if (value === undefined || value === null || value === "") {
			return null
		}
		return (
			<tr key={key} className="border-b last:border-b-0">
				<td className="px-3 py-2 font-medium bg-muted dark:bg-muted/40 align-top w-40">{label}</td>
				<td className="px-3 py-2 break-all whitespace-pre-wrap">{value}</td>
			</tr>
		)
	}

	// vCPUs: qemu uses sockets * cores, lxc uses cores (unset means all host CPUs)
	const cores = num(config.cores)
	const sockets = num(config.sockets)
	const vcpus = num(config.vcpus) || (cores ? cores * (sockets || 1) : guest.maxcpu)
	const memoryMb = num(config.memory)
	const balloonMb = num(config.balloon)
	const ha = status.ha as { managed?: number; state?: string } | undefined
	const qmpStatus = typeof status.qmpstatus === "string" && status.qmpstatus !== guest.status ? status.qmpstatus : ""
	const lock = displayValue(status.lock ?? config.lock)
	const pid = num(status.pid)
	const swap = num(status.swap)
	const maxswap = num(status.maxswap)

	const pressureRows = pressureFields
		.filter(([key]) => status[key] !== undefined)
		.map(([key, label]) => renderRow(key, label, `${decimalString(num(status[key]), 2)}%`))

	const configEntries = Object.entries(config)
		.filter(([key]) => key !== "digest" && key !== "description")
		.sort(([a], [b]) => a.localeCompare(b))

	return (
		<Sheet open={sheetOpen} onOpenChange={setSheetOpen}>
			<SheetContent className="w-full min-w-0 sm:max-w-220 p-6 overflow-y-auto">
				<SheetHeader className="p-0">
					<SheetTitle>{guest.name}</SheetTitle>
					<SheetDescription className="flex flex-wrap items-center gap-x-2 gap-y-1">
						<Link className="hover:underline" href={getPagePath($router, "system", { id: guest.system })}>
							{$allSystemsById.get()[guest.system]?.name ?? ""}
						</Link>
						<Separator orientation="vertical" className="h-2.5 bg-muted-foreground opacity-70" />
						{guestTypeLabel(guest.type)} {guest.vmid}
						{guest.hastate && (
							<>
								<Separator orientation="vertical" className="h-2.5 bg-muted-foreground opacity-70" />
								HA: {guest.hastate}
							</>
						)}
					</SheetDescription>
				</SheetHeader>

				<div className="grid gap-5 mt-4">
					{error && (
						<Alert className="border-destructive/50 text-destructive dark:border-destructive/60 dark:text-destructive">
							<AlertTitle>
								<Trans>Error</Trans>
							</AlertTitle>
							<AlertDescription>{error}</AlertDescription>
						</Alert>
					)}
					{isLoading && (
						<div className="flex items-center gap-2 text-sm text-muted-foreground">
							<LoaderCircleIcon className="size-4 animate-spin" />
							<Trans>Loading...</Trans>
						</div>
					)}

					<div className="border rounded-md">
						<table className="w-full text-sm">
							<tbody>
								{renderRow(
									"status",
									t`Status`,
									<span className="flex items-center gap-2">
										<GuestStatusBadge status={guest.status} />
										{qmpStatus && <span className="text-muted-foreground">({qmpStatus})</span>}
									</span>
								)}
								{running && renderRow("uptime", t`Uptime`, secondsToUptimeString(guest.uptime))}
								{renderRow("ostype", t`OS`, displayValue(config.ostype))}
								{renderRow("hostname", t`Hostname`, displayValue(config.hostname))}
								{renderRow("vcpus", t`vCPUs`, vcpus ? decimalString(vcpus, vcpus % 1 ? 2 : 0) : undefined)}
								{renderRow(
									"memory",
									t`Memory`,
									running && guest.maxmem
										? `${formatGuestMemory(guest.mem)} / ${formatGuestMemory(guest.maxmem)}`
										: memoryMb
											? formatGuestMemory(memoryMb * 1024 * 1024)
											: undefined
								)}
								{balloonMb > 0 && renderRow("balloon", t`Balloon minimum`, formatGuestMemory(balloonMb * 1024 * 1024))}
								{maxswap > 0 &&
									renderRow("swap", t`Swap`, `${formatGuestMemory(swap || 0)} / ${formatGuestMemory(maxswap)}`)}
								{renderRow(
									"disk",
									t`Disk`,
									guest.disk
										? `${formatGuestBytes(guest.disk)} / ${formatGuestBytes(guest.maxdisk)}`
										: guest.maxdisk
											? formatGuestBytes(guest.maxdisk)
											: undefined
								)}
								{ha?.managed ? renderRow("ha", t`High availability`, ha.state) : null}
								{renderRow("lock", t`Lock`, lock)}
								{pid > 0 && renderRow("pid", "PID", pid)}
								{renderRow(
									"tags",
									t`Tags`,
									guest.tags
										?.split(/[;,\s]+/)
										.filter(Boolean)
										.join(", ")
								)}
							</tbody>
						</table>
					</div>

					{pressureRows.length > 0 && (
						<div>
							<h3 className="text-sm font-medium mb-3">
								<Trans>Pressure</Trans>
							</h3>
							<div className="border rounded-md">
								<table className="w-full text-sm">
									<tbody>{pressureRows}</tbody>
								</table>
							</div>
						</div>
					)}

					{typeof config.description === "string" && config.description.trim() && (
						<div>
							<h3 className="text-sm font-medium mb-3">
								<Trans>Notes</Trans>
							</h3>
							<div className="border rounded-md px-3 py-2 text-sm whitespace-pre-wrap break-words">
								{config.description.trim()}
							</div>
						</div>
					)}

					{details?.configError && (
						<div>
							<h3 className="text-sm font-medium mb-3">
								<Trans>Configuration</Trans>
							</h3>
							<div className="border rounded-md px-3 py-2 text-sm text-muted-foreground break-words">
								<Trans>Configuration unavailable</Trans>: {details.configError}
							</div>
						</div>
					)}

					{configEntries.length > 0 && (
						<div>
							<h3 className="text-sm font-medium mb-3">
								<Trans>Configuration</Trans>
							</h3>
							<div className="border rounded-md">
								<table className="w-full text-sm">
									<tbody>
										{configEntries.map(([key, value]) => renderRow(`config-${key}`, key, displayValue(value)))}
									</tbody>
								</table>
							</div>
						</div>
					)}
				</div>
			</SheetContent>
		</Sheet>
	)
}
