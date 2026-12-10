import { useEffect, useState } from "react"
import { t } from "@lingui/core/macro"
import { Area, AreaChart, CartesianGrid, YAxis } from "recharts"
import { ChartContainer, xAxis } from "@/components/ui/chart"
import { chartMargin } from "@/lib/utils"
import { $chartTime } from "@/lib/stores"
import { useStore } from "@nanostores/react"
import { getStats } from "./chart-data"

type AdguardSample = {
	q?: number
	bf?: number
	bs?: number
	bp?: number
	ums?: number
	uc?: number
	pe?: boolean
	off?: number
	cl?: { ip: string; hn?: string; q: number }[]
	dm?: { n: string; c: number }[]
	bd?: { n: string; c: number }[]
}

type AdguardRecord = { created: string; stats: AdguardSample }

function mergeCounts(rows: { n: string; c: number }[][]) {
	const totals = new Map<string, number>()
	for (const row of rows) {
		for (const item of row) {
			totals.set(item.n, (totals.get(item.n) ?? 0) + item.c)
		}
	}
	return [...totals.entries()].sort((a, b) => b[1] - a[1] || a[0].localeCompare(b[0])).slice(0, 20)
}

function mergeClients(rows: { ip: string; hn?: string; q: number }[][]) {
	const totals = new Map<string, { hn: string; q: number }>()
	for (const row of rows) {
		for (const item of row) {
			const got = totals.get(item.ip) ?? { hn: "", q: 0 }
			got.q += item.q
			if (item.hn) got.hn = item.hn
			totals.set(item.ip, got)
		}
	}
	return [...totals.entries()].sort((a, b) => b[1].q - a[1].q || a[0].localeCompare(b[0])).slice(0, 20)
}

/** AdGuard totals and tops for the same chart range as CPU and memory. */
export function AdguardPanel({ systemId, configured }: { systemId: string; configured: boolean }) {
	const chartTime = useStore($chartTime)
	const [records, setRecords] = useState<AdguardRecord[]>([])

	useEffect(() => {
		if (!systemId || !chartTime || chartTime === "1m") {
			setRecords([])
			return
		}
		let cancelled = false
		getStats<AdguardRecord>("adguard_stats", systemId, chartTime).then(
			(rows) => {
				if (!cancelled) setRecords(rows)
			},
			() => {
				if (!cancelled) setRecords([])
			}
		)
		return () => {
			cancelled = true
		}
	}, [systemId, chartTime])

	if (!configured && records.length === 0) return null

	let queries = 0
	let filtering = 0
	let safe = 0
	let parental = 0
	let upstreamMs = 0
	let upstreamCount = 0
	let off = 0
	const clients: { ip: string; hn?: string; q: number }[][] = []
	const domains: { n: string; c: number }[][] = []
	const blocked: { n: string; c: number }[][] = []
	const points = records.map((row) => {
		const stats = row.stats ?? {}
		queries += stats.q ?? 0
		filtering += stats.bf ?? 0
		safe += stats.bs ?? 0
		parental += stats.bp ?? 0
		upstreamMs += stats.ums ?? 0
		upstreamCount += stats.uc ?? 0
		off += stats.off ?? 0
		if (stats.cl) clients.push(stats.cl)
		if (stats.dm) domains.push(stats.dm)
		if (stats.bd) blocked.push(stats.bd)
		return {
			created: new Date(row.created).getTime(),
			queries: stats.q ?? 0,
			filtering: stats.bf ?? 0,
			safe: stats.bs ?? 0,
			parental: stats.bp ?? 0,
		}
	})
	const blockedTotal = filtering + safe + parental
	const upstream = upstreamCount > 0 ? (upstreamMs / upstreamCount).toFixed(1) : "—"

	return (
		<div className="rounded-lg border p-4 space-y-4">
			<div>
				<h3 className="font-medium">{t`AdGuard Home`}</h3>
				<p className="text-sm text-muted-foreground">
					{t`Totals for the selected time range.`}{" "}
					{off > 0 ? t`Protection was off for ${off} minute(s).` : null}
				</p>
			</div>
			<div className="grid gap-3 sm:grid-cols-2 xl:grid-cols-4">
				<Stat label={t`DNS queries`} value={queries} extra={share(blockedTotal, queries)} extraLabel={t`blocked`} />
				<Stat label={t`Blocked by filters`} value={filtering} extra={share(filtering, queries)} />
				<Stat label={t`Malware and phishing`} value={safe} extra={share(safe, queries)} />
				<Stat label={t`Adult sites`} value={parental} extra={share(parental, queries)} />
			</div>
			<p className="text-sm text-muted-foreground">
				{t`Average upstream response time`}: {upstream} ms
			</p>
			{points.length > 0 && (
				<ChartContainer className="h-48 w-full">
					<AreaChart data={points} margin={chartMargin}>
						<CartesianGrid vertical={false} />
						{xAxis(chartTime, points.at(-1)?.created ?? Date.now())}
						<YAxis width={32} />
						<Area dataKey="queries" stroke="var(--chart-1)" fill="var(--chart-1)" fillOpacity={0.2} />
						<Area dataKey="filtering" stroke="var(--chart-2)" fill="var(--chart-2)" fillOpacity={0.2} />
						<Area dataKey="safe" stroke="var(--chart-3)" fill="var(--chart-3)" fillOpacity={0.2} />
						<Area dataKey="parental" stroke="var(--chart-4)" fill="var(--chart-4)" fillOpacity={0.2} />
					</AreaChart>
				</ChartContainer>
			)}
			<div className="grid gap-4 lg:grid-cols-3">
				<TopList title={t`Top clients`} rows={mergeClients(clients).map(([ip, item]) => ({ name: item.hn ? `${item.hn} (${ip})` : ip, value: `${item.q} · ${share(item.q, queries)}` }))} />
				<TopList title={t`Top queried domains`} rows={mergeCounts(domains).map(([name, count]) => ({ name, value: String(count) }))} />
				<TopList title={t`Top blocked domains`} rows={mergeCounts(blocked).map(([name, count]) => ({ name, value: String(count) }))} />
			</div>
		</div>
	)
}

function share(part: number, total: number) {
	if (total <= 0) return "—"
	return `${((part / total) * 100).toFixed(1)}%`
}

function Stat({ label, value, extra, extraLabel }: { label: string; value: number; extra: string; extraLabel?: string }) {
	return (
		<div>
			<div className="text-sm text-muted-foreground">{label}</div>
			<div className="text-2xl font-medium tabular-nums">{value}</div>
			<div className="text-xs text-muted-foreground">
				{extra}
				{extraLabel ? ` ${extraLabel}` : ""}
			</div>
		</div>
	)
}

function TopList({ title, rows }: { title: string; rows: { name: string; value: string }[] }) {
	return (
		<div>
			<div className="mb-2 text-sm font-medium">{title}</div>
			{rows.length === 0 ? (
				<p className="text-sm text-muted-foreground">{t`No data for this range.`}</p>
			) : (
				<ul className="space-y-1 text-sm">
					{rows.map((row) => (
						<li key={row.name} className="flex justify-between gap-3">
							<span className="truncate">{row.name}</span>
							<span className="tabular-nums text-muted-foreground">{row.value}</span>
						</li>
					))}
				</ul>
			)}
		</div>
	)
}
