import { lazy } from "react"
import { useIntersectionObserver } from "@/lib/use-intersection-observer"
import { cn } from "@/lib/utils"
import { useNetworkMonitors } from "@/lib/use-network-monitors"
import { useSpeedtests } from "@/lib/use-speedtests"

const ContainersTable = lazy(() => import("../../containers-table/containers-table"))

export function LazyContainersTable({ systemId }: { systemId: string }) {
	const { isIntersecting, ref } = useIntersectionObserver({ rootMargin: "90px" })
	return (
		<div ref={ref} className={cn(isIntersecting && "contents")}>
			{isIntersecting && <ContainersTable systemId={systemId} />}
		</div>
	)
}

export const ProxmoxTable = lazy(() => import("../../proxmox-table/proxmox-table"))

export function LazyProxmoxTable({ systemId }: { systemId: string }) {
	const { isIntersecting, ref } = useIntersectionObserver({ rootMargin: "90px" })
	return (
		<div ref={ref} className={cn(isIntersecting && "contents")}>
			{/* key resets the table when navigating directly between systems */}
			{isIntersecting && <ProxmoxTable key={systemId} systemId={systemId} />}
		</div>
	)
}

const SmartTable = lazy(() => import("./smart-table"))

export function LazySmartTable({ systemId }: { systemId: string }) {
	const { isIntersecting, ref } = useIntersectionObserver({ rootMargin: "90px" })
	return (
		<div ref={ref} className={cn(isIntersecting && "contents")}>
			{isIntersecting && <SmartTable systemId={systemId} />}
		</div>
	)
}

const ZfsTable = lazy(() => import("./storage-pools-table"))

export function LazyZfsTable({ systemId }: { systemId: string }) {
	const { isIntersecting, ref } = useIntersectionObserver({ rootMargin: "90px" })
	return (
		<div ref={ref} className={cn(isIntersecting && "contents")}>
			{isIntersecting && <ZfsTable systemId={systemId} />}
		</div>
	)
}

export const SystemdTable = lazy(() => import("../../systemd-table/systemd-table"))

export function LazySystemdTable({ systemId }: { systemId: string }) {
	const { isIntersecting, ref } = useIntersectionObserver()
	return (
		<div ref={ref} className={cn(isIntersecting && "contents")}>
			{isIntersecting && <SystemdTable systemId={systemId} />}
		</div>
	)
}

const PackageUpdatesTable = lazy(() => import("./package-updates-table"))

export function LazyPackageUpdatesTable({
	systemId,
	counts,
	isOnline,
}: {
	systemId: string
	counts: string
	isOnline: boolean
}) {
	const { isIntersecting, ref } = useIntersectionObserver({ rootMargin: "90px" })
	return (
		<div ref={ref} className={cn(isIntersecting && "contents")}>
			{isIntersecting && <PackageUpdatesTable systemId={systemId} counts={counts} isOnline={isOnline} />}
		</div>
	)
}

const NetworkMonitorsTable = lazy(() => import("../../network-monitors-table/network-monitors-table"))

export function LazyNetworkMonitorsTable({ systemId }: { systemId: string }) {
	const { isIntersecting, ref } = useIntersectionObserver({ rootMargin: "90px" })
	return (
		<div ref={ref} className={cn(isIntersecting && "contents")}>
			{isIntersecting && <SystemNetworkMonitorsTable systemId={systemId} />}
		</div>
	)
}

function SystemNetworkMonitorsTable({ systemId }: { systemId: string }) {
	const { monitors, isLoading } = useNetworkMonitors({ systemId })
	// hide the section for systems without monitors (they can be added from the Monitors page)
	if (!monitors.length) {
		return null
	}
	return <NetworkMonitorsTable systemId={systemId} monitors={monitors} isLoading={isLoading} />
}

const SpeedtestsTable = lazy(() => import("../../speedtests-table/speedtests-table"))

export function LazySpeedtestsTable({ systemId }: { systemId: string }) {
	const { isIntersecting, ref } = useIntersectionObserver({ rootMargin: "90px" })
	return (
		<div ref={ref} className={cn(isIntersecting && "contents")}>
			{isIntersecting && <SystemSpeedtestsTable systemId={systemId} />}
		</div>
	)
}

function SystemSpeedtestsTable({ systemId }: { systemId: string }) {
	const { speedtests, isLoading } = useSpeedtests({ systemId })
	// hide the section for systems without speedtests (they can be added from the Speedtests page)
	if (!speedtests.length) {
		return null
	}
	return <SpeedtestsTable systemId={systemId} speedtests={speedtests} isLoading={isLoading} />
}
