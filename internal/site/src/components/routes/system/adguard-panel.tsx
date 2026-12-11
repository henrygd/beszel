import { useEffect, useState } from "react"
import { t } from "@lingui/core/macro"
import { useStore } from "@nanostores/react"
import AreaChartDefault from "@/components/charts/area-chart"
import { Card, CardDescription, CardHeader, CardTitle } from "@/components/ui/card"
import { $chartTime, $direction } from "@/lib/stores"
import { formatNumber } from "@/lib/utils"
import type { AdguardStatsRecord, ChartData } from "@/types"
import { ChartCard } from "./chart-card"
import { getStats } from "./chart-data"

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

function share(part: number, total: number) {
	if (total <= 0) return "—"
	return `${((part / total) * 100).toFixed(1)}%`
}

/** AdGuard totals and tops for the same chart range as CPU and memory. */
export function AdguardPanel({ systemId, configured }: { systemId: string; configured: boolean }) {
	const chartTime = useStore($chartTime)
	const direction = useStore($direction)
	const [records, setRecords] = useState<AdguardStatsRecord[]>([])

	useEffect(() => {
		if (!systemId || !chartTime || chartTime === "1m") {
			setRecords([])
			return
		}
		let cancelled = false
		getStats<AdguardStatsRecord>("adguard_stats", systemId, chartTime).then(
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
			created: row.created == null ? 0 : new Date(row.created).getTime(),
			queries: stats.q ?? 0,
			filtering: stats.bf ?? 0,
			safe: stats.bs ?? 0,
			parental: stats.bp ?? 0,
		}
	})
	const blockedTotal = filtering + safe + parental
	const upstream = upstreamCount > 0 ? (upstreamMs / upstreamCount).toFixed(1) : "—"
	const chartData: ChartData = {
		chartTime,
		orientation: direction === "rtl" ? "right" : "left",
		agentVersion: { major: 0, minor: 0, patch: 0 },
		systemStats: [],
		containerData: [],
	}

	return (
		<div className="grid gap-4 lg:grid-cols-3">
			<Card className="col-span-full px-3 py-5 sm:py-6 sm:px-6">
				<CardHeader className="gap-1.5 p-0 mb-4">
					<CardTitle>{t`AdGuard Home`}</CardTitle>
					<CardDescription>
						{t`Totals for the selected time range.`} {off > 0 ? t`Protection was off for ${off} minute(s).` : null}
					</CardDescription>
				</CardHeader>
				<div className="grid grid-cols-2 gap-4 xl:grid-cols-4">
					<Stat label={t`DNS queries`} value={queries} extra={share(blockedTotal, queries)} extraLabel={t`blocked`} />
					<Stat label={t`Blocked by filters`} value={filtering} extra={share(filtering, queries)} />
					<Stat label={t`Malware and phishing`} value={safe} extra={share(safe, queries)} />
					<Stat label={t`Adult sites`} value={parental} extra={share(parental, queries)} />
				</div>
				<p className="mt-4 text-sm text-muted-foreground">
					{t`Average upstream response time`}: {upstream} ms
				</p>
			</Card>
			<ChartCard
				className="col-span-full"
				grid
				legend
				empty={points.length === 0}
				title={t`DNS queries`}
				description={t`Totals for the selected time range.`}
			>
				<AreaChartDefault
					chartData={chartData}
					customData={points}
					legend
					dataPoints={[
						{ label: t`DNS queries`, dataKey: (row) => row.queries, color: 1, opacity: 0.35 },
						{ label: t`Blocked by filters`, dataKey: (row) => row.filtering, color: 3, opacity: 0.35 },
						{ label: t`Malware and phishing`, dataKey: (row) => row.safe, color: 5, opacity: 0.35 },
						{ label: t`Adult sites`, dataKey: (row) => row.parental, color: 2, opacity: 0.35 },
					]}
					tickFormatter={(value) => formatNumber(value)}
					contentFormatter={({ value }) => formatNumber(value)}
				/>
			</ChartCard>
			<TopList
				title={t`Top clients`}
				rows={mergeClients(clients).map(([ip, item]) => ({
					name: item.hn ? `${item.hn} (${ip})` : ip,
					value: `${formatNumber(item.q)} · ${share(item.q, queries)}`,
				}))}
			/>
			<TopList
				title={t`Top queried domains`}
				rows={mergeCounts(domains).map(([name, count]) => ({ name, value: formatNumber(count) }))}
			/>
			<TopList
				title={t`Top blocked domains`}
				rows={mergeCounts(blocked).map(([name, count]) => ({ name, value: formatNumber(count) }))}
			/>
		</div>
	)
}

function Stat({
	label,
	value,
	extra,
	extraLabel,
}: {
	label: string
	value: number
	extra: string
	extraLabel?: string
}) {
	return (
		<div>
			<div className="text-sm text-muted-foreground">{label}</div>
			<div className="text-2xl font-semibold tabular-nums tracking-tight">{formatNumber(value)}</div>
			<div className="text-sm text-muted-foreground">
				{extra}
				{extraLabel ? ` ${extraLabel}` : ""}
			</div>
		</div>
	)
}

function TopList({ title, rows }: { title: string; rows: { name: string; value: string }[] }) {
	return (
		<Card className="px-3 py-5 sm:py-6 sm:px-6">
			<CardHeader className="gap-1.5 p-0 mb-3 sm:mb-4">
				<CardTitle>{title}</CardTitle>
			</CardHeader>
			{rows.length === 0 ? (
				<CardDescription>{t`No data for this range.`}</CardDescription>
			) : (
				<ul className="divide-y divide-border/60 text-sm">
					{rows.map((row) => (
						<li key={row.name} className="flex items-center justify-between gap-3 py-2">
							<span className="truncate">{row.name}</span>
							<span className="shrink-0 tabular-nums text-muted-foreground">{row.value}</span>
						</li>
					))}
				</ul>
			)}
		</Card>
	)
}
