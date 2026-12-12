import { useEffect, useState } from "react"
import { plural, t } from "@lingui/core/macro"
import { Badge } from "@/components/ui/badge"
import { Card, CardDescription, CardHeader, CardTitle } from "@/components/ui/card"
import { pb } from "@/lib/api"
import { applyRaidDevices, getRaidStatus, type RaidDevice, type RaidStatus } from "./raid-status"

const raidFields = "id,system,name,state,type,attributes"

function statusText(status: RaidStatus) {
	const label =
		status.label === "ok"
			? t`OK`
			: status.label === "rebuilding"
				? t`Rebuilding`
				: status.label === "failed"
					? t`Failed`
					: t`Degraded`
	return status.progress === undefined ? label : `${label} · ${status.progress}%`
}

/** Linux MD RAID arrays for the system, above the disk charts. */
export function RaidArrays({ systemId }: { systemId: string }) {
	const [devices, setDevices] = useState<RaidDevice[] | null>(null)

	useEffect(() => {
		const controller = new AbortController()
		let active = true
		pb.collection<RaidDevice>("smart_devices")
			.getFullList({
				filter: pb.filter("system = {:system} && type = {:type}", { system: systemId, type: "mdraid" }),
				fields: raidFields,
				sort: "name",
				signal: controller.signal,
			})
			.then((rows) => {
				if (active) setDevices(rows)
			})
			.catch((error: { isAbort?: boolean }) => {
				if (active && !error.isAbort) setDevices([])
			})
		return () => {
			active = false
			controller.abort()
		}
	}, [systemId])

	useEffect(() => {
		let unsubscribe: (() => Promise<void>) | undefined
		let cancelled = false
		;(async () => {
			try {
				const unsubscribeThis = await pb.collection<RaidDevice>("smart_devices").subscribe("*", (event) => {
					setDevices((current) => applyRaidDevices(current ?? [], event.action, event.record, systemId))
				})
				if (cancelled) {
					await unsubscribeThis()
					return
				}
				unsubscribe = unsubscribeThis
			} catch (error) {
				console.error("Failed to subscribe to RAID updates:", error)
			}
		})()
		return () => {
			cancelled = true
			unsubscribe?.()
		}
	}, [systemId])

	if (!devices?.length) return null

	const rows = [...devices].sort((a, b) => a.name.localeCompare(b.name))
	return (
		<Card className="col-span-full px-3 py-5 sm:py-6 sm:px-6">
			<CardHeader className="gap-1.5 p-0 mb-3 sm:mb-4">
				<CardTitle>{t`RAID Arrays`}</CardTitle>
				{rows.length > 1 && (
					<CardDescription>{plural(rows.length, { one: "# array", other: "# arrays" })}</CardDescription>
				)}
			</CardHeader>
			<ul className="divide-y divide-border/60 text-sm">
				{rows.map((device) => {
					const status = getRaidStatus(device)
					return (
						<li key={device.id} className="flex items-center justify-between gap-3 py-2">
							<span className="break-all">{device.name}</span>
							<Badge variant={status.variant}>{statusText(status)}</Badge>
						</li>
					)
				})}
			</ul>
		</Card>
	)
}
