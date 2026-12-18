import { useStore } from "@nanostores/react"
import { getPagePath } from "@nanostores/router"
import { subscribeKeys } from "nanostores"
import { useCallback, useEffect, useMemo, useRef, useState } from "react"
import { useContainerChartConfigs } from "@/components/charts/hooks"
import { pb, queueUserSettings } from "@/lib/api"
import { SystemStatus } from "@/lib/enums"
import {
	$allSystemsById,
	$allSystemsByName,
	$chartRange,
	$chartSync,
	$chartTime,
	$containerFilter,
	$containerStackFilter,
	$containerStacks,
	$direction,
	$maxValues,
	$proxmoxFilter,
	$systems,
	$userSettings,
	getUserChartTime,
} from "@/lib/stores"
import { chartTimeData, listen, parseSemVer } from "@/lib/utils"
import type {
	ChartData,
	ChartSync,
	ContainerRecord,
	ContainerStatsRecord,
	PveGuestStats,
	PveStatsRecord,
	SystemDetailsRecord,
	SystemInfo,
	SystemRecord,
	SystemStats,
	SystemStatsRecord,
} from "@/types"
import { $router, navigate } from "../../router"
import {
	appendData,
	cache,
	getRangeStats,
	getStats,
	makeContainerData,
	makeContainerPoint,
	makePveData,
	makePvePoint,
} from "./chart-data"

export type SystemData = ReturnType<typeof useSystemData>

export function useSystemData(id: string) {
	const direction = useStore($direction)
	const systems = useStore($systems)
	const range = useStore($chartRange)
	const presetChartTime = useStore($chartTime)
	const chartTime = range ? range.chartTime : presetChartTime
	const maxValues = useStore($maxValues)
	const chartSync = useStore($chartSync)
	const [grid, _setGrid] = useState<boolean>(
		() => $userSettings.get().grid ?? JSON.parse(localStorage.getItem("besz-grid") ?? "null") ?? true
	)
	const [displayMode, _setDisplayMode] = useState<"default" | "tabs">(
		() =>
			$userSettings.get().displayMode ??
			(JSON.parse(localStorage.getItem("besz-displayMode") || "null") as "default" | "tabs" | null) ??
			"default"
	)

	const applied = useRef(new Set<string>())
	useEffect(() => {
		return subscribeKeys($userSettings, ["grid", "displayMode"], (vals) => {
			if (!applied.current.has("grid") && vals.grid !== undefined) {
				applied.current.add("grid")
				_setGrid(vals.grid)
			}
			if (!applied.current.has("displayMode") && vals.displayMode !== undefined) {
				applied.current.add("displayMode")
				_setDisplayMode(vals.displayMode)
			}
		})
	}, [])

	const setGrid = useCallback((v: boolean) => {
		_setGrid(v)
		localStorage.setItem("besz-grid", JSON.stringify(v))
		$userSettings.setKey("grid", v)
		queueUserSettings({ grid: v })
	}, [])
	const setDisplayMode = useCallback((v: "default" | "tabs") => {
		_setDisplayMode(v)
		localStorage.setItem("besz-displayMode", JSON.stringify(v))
		$userSettings.setKey("displayMode", v)
		queueUserSettings({ displayMode: v })
	}, [])
	const setChartSync = useCallback((v: ChartSync) => {
		$userSettings.setKey("chartSync", v)
		queueUserSettings({ chartSync: v })
	}, [])
	const [activeTab, setActiveTabRaw] = useState("core")
	const [mountedTabs, setMountedTabs] = useState(() => new Set<string>(["core"]))
	const tabsRef = useRef<string[]>(["core", "disk"])

	function setActiveTab(tab: string) {
		setActiveTabRaw(tab)
		setMountedTabs((prev) => (prev.has(tab) ? prev : new Set([...prev, tab])))
	}
	const [system, setSystem] = useState({} as SystemRecord)
	const [systemStats, setSystemStats] = useState([] as SystemStatsRecord[])
	const [containerData, setContainerData] = useState([] as ChartData["containerData"])
	const [pveData, setPveData] = useState([] as ChartData["containerData"])
	const persistChartTime = useRef(false)
	const statsRequestId = useRef(0)
	const [chartLoading, setChartLoading] = useState(true)
	const [details, setDetails] = useState<SystemDetailsRecord>({} as SystemDetailsRecord)

	useEffect(() => {
		return () => {
			if (!persistChartTime.current) {
				$chartTime.set(getUserChartTime())
				$chartRange.set(null)
			}
			persistChartTime.current = false
			setSystemStats([])
			setContainerData([])
			setPveData([])
			setDetails({} as SystemDetailsRecord)
			$containerFilter.set("")
			$proxmoxFilter.set("")
			$containerStackFilter.set(new Set())
			$containerStacks.set({})
		}
	}, [id])

	// find matching system and update when it changes
	useEffect(() => {
		if (!systems.length) {
			return
		}
		// allow old system-name slug to work
		const store = $allSystemsById.get()[id] ? $allSystemsById : $allSystemsByName
		return subscribeKeys(store, [id], (newSystems) => {
			const sys = newSystems[id]
			if (sys) {
				setSystem(sys)
				document.title = `${sys?.name} / Beszel`
			}
		})
	}, [id, systems.length])

	// hide 1m chart time if system agent version is less than 0.13.0
	useEffect(() => {
		if (parseSemVer(system?.info?.v) < parseSemVer("0.13.0")) {
			$chartTime.set("1h")
		}
	}, [system?.info?.v])

	// fetch system details
	useEffect(() => {
		// if system.info.m exists, agent is old version without system details
		if (!system.id || system.info?.m) {
			return
		}
		let cancelled = false
		pb.collection<SystemDetailsRecord>("system_details")
			.getOne(system.id, {
				fields: "hostname,kernel,cores,threads,sockets,cpu,os,os_name,arch,memory,podman",
				headers: {
					"Cache-Control": "public, max-age=60",
				},
			})
			.then((details) => {
				if (!cancelled) setDetails(details)
			})
			.catch((error) => {
				if (!cancelled) console.error("Failed to fetch system details", error)
			})
		return () => {
			cancelled = true
		}
	}, [system.id])

	// Share chart config computation for all container charts
	const containerChartConfigs = useContainerChartConfigs(containerData)
	const pveChartConfigs = useContainerChartConfigs(pveData)

	// Container names in the charts. Stacks only need to be refetched when this set changes,
	// not on every system update.
	const containerNamesKey = useMemo(
		() => Object.keys(containerChartConfigs.cpu).sort().join("\n"),
		[containerChartConfigs]
	)

	// fetch container stacks for the chart stack filter (stacks are not kept in the stats history)
	useEffect(() => {
		if (!system.id || !containerNamesKey) {
			return
		}
		let cancelled = false
		pb.collection<ContainerRecord>("containers")
			.getFullList({
				fields: "name,stack",
				filter: pb.filter("system={:system} && stack!=''", { system: system.id }),
			})
			.then((items) => {
				if (cancelled) {
					return
				}
				const stacks: Record<string, string> = {}
				for (const { name, stack } of items) {
					if (stack) {
						stacks[name] = stack
					}
				}
				$containerStacks.set(stacks)
			})
			.catch(() => {})
		return () => {
			cancelled = true
		}
	}, [system.id, containerNamesKey])

	// subscribe to realtime metrics if chart time is 1m
	useEffect(() => {
		let unsub = () => {}
		// subscribe() resolves only after the server confirms the subscription. If the
		// effect is cleaned up before that (e.g. switching back to 1h quickly, or a slow
		// realtime connection behind a proxy), unsub is still the no-op above, so the
		// subscription would stay active and its 1m points would overwrite the history.
		let cancelled = false
		if (!system.id || chartTime !== "1m") {
			return
		}
		if (system.status !== SystemStatus.Up || parseSemVer(system?.info?.v).minor < 13) {
			$chartTime.set("1h")
			return
		}
		let isFirst = true
		const { expectedInterval } = chartTimeData["1m"]
		pb.realtime
			.subscribe(
				`rt_metrics`,
				(data: { container: ContainerStatsRecord[]; pve?: PveGuestStats[]; info: SystemInfo; stats: SystemStats }) => {
					if (cancelled) {
						return
					}
					const now = Date.now()
					const statsPoint = { created: now, stats: data.stats } as SystemStatsRecord
					const containerPoint =
						data.container?.length > 0
							? makeContainerPoint(now, data.container as unknown as ContainerStatsRecord["stats"])
							: null
					const pvePoint = data.pve?.length ? makePvePoint(now, data.pve) : null
					// on first message, make sure we clear out data from other time periods
					if (isFirst) {
						isFirst = false
						setSystemStats([statsPoint])
						setContainerData(containerPoint ? [containerPoint] : [])
						setPveData(pvePoint ? [pvePoint] : [])
						return
					}
					setSystemStats((prev) => appendData(prev, [statsPoint], expectedInterval, 60))
					if (containerPoint) {
						setContainerData((prev) => appendData(prev, [containerPoint], expectedInterval, 60))
					}
					setPveData((prev) => {
						if (!pvePoint && !prev.length) return prev
						// Keep the window moving even when no guests are running.
						return appendData(prev, [pvePoint ?? makePvePoint(now, [])], expectedInterval, 60)
					})
				},
				{ query: { system: system.id } }
			)
			.then((us) => {
				if (cancelled) {
					us()
					return
				}
				unsub = us
			})
		return () => {
			cancelled = true
			unsub?.()
		}
	}, [chartTime, system.id])

	const agentVersion = useMemo(() => parseSemVer(system?.info?.v), [system?.info?.v])

	const chartData: ChartData = useMemo(() => {
		return {
			systemStats,
			containerData,
			chartTime,
			range: range ?? undefined,
			orientation: direction === "rtl" ? "right" : "left",
			agentVersion,
		}
	}, [systemStats, containerData, direction])

	// get stats for a custom range. Past data doesn't change, so it is fetched once per range.
	useEffect(() => {
		const requestId = ++statsRequestId.current
		if (!system.id || !range) {
			return
		}
		const systemId = system.id
		const { expectedInterval } = chartTimeData[chartTime]
		setChartLoading(true)
		Promise.allSettled([
			getRangeStats<SystemStatsRecord>("system_stats", systemId, chartTime, range),
			getRangeStats<ContainerStatsRecord>("container_stats", systemId, chartTime, range),
			system.info?.pvc
				? getRangeStats<PveStatsRecord>("pve_stats", systemId, chartTime, range)
				: Promise.resolve([] as PveStatsRecord[]),
		]).then(([systemStats, containerStats, pveStats]) => {
			if (requestId !== statsRequestId.current) {
				return
			}
			setChartLoading(false)
			setSystemStats(systemStats.status === "fulfilled" ? appendData([], systemStats.value, expectedInterval) : [])
			setContainerData(
				containerStats.status === "fulfilled"
					? appendData([], makeContainerData(containerStats.value), expectedInterval)
					: []
			)
			setPveData(pveStats.status === "fulfilled" ? appendData([], makePveData(pveStats.value), expectedInterval) : [])
		})
	}, [system.id, system.info?.pvc, range, chartTime])

	// get stats when system "changes." (Not just system to system,
	// also when new info comes in via systemManager realtime connection, indicating an update)
	useEffect(() => {
		// the custom range effect above owns the request id while a range is set
		if (range) {
			return
		}
		const requestId = ++statsRequestId.current
		if (!system.id || !chartTime || chartTime === "1m") {
			return
		}

		const systemId = system.id
		const { expectedInterval } = chartTimeData[chartTime]
		const ss_cache_key = `${systemId}_${chartTime}_system_stats`
		const cs_cache_key = `${systemId}_${chartTime}_container_stats`
		const ps_cache_key = `${systemId}_${chartTime}_pve_stats`

		const cachedSystemStats = cache.get(ss_cache_key) as SystemStatsRecord[] | undefined
		const cachedContainerData = cache.get(cs_cache_key) as ChartData["containerData"] | undefined
		const cachedPveData = cache.get(ps_cache_key) as ChartData["containerData"] | undefined

		// Render from cache immediately if available
		if (cachedSystemStats?.length) {
			setSystemStats(cachedSystemStats)
			setContainerData(cachedContainerData || [])
			setPveData(cachedPveData || [])
			setChartLoading(false)

			// Skip the fetch if the latest cached point is recent enough that no new point is expected yet
			const lastCreated = cachedSystemStats.at(-1)?.created as number | undefined
			if (lastCreated && Date.now() - lastCreated < expectedInterval * 0.9) {
				return
			}
		} else {
			setChartLoading(true)
		}

		Promise.allSettled([
			getStats<SystemStatsRecord>("system_stats", systemId, chartTime, cachedSystemStats),
			getStats<ContainerStatsRecord>("container_stats", systemId, chartTime, cachedContainerData),
			// skip the request for systems without Proxmox configured
			system.info?.pvc || cachedPveData?.length
				? getStats<PveStatsRecord>("pve_stats", systemId, chartTime, cachedPveData)
				: Promise.resolve([] as PveStatsRecord[]),
		]).then(([systemStats, containerStats, pveStats]) => {
			// Ignore responses for a previous system or chart time
			if (requestId !== statsRequestId.current) {
				return
			}

			setChartLoading(false)

			// make new system stats
			let systemData = (cache.get(ss_cache_key) || []) as SystemStatsRecord[]
			if (systemStats.status === "fulfilled" && systemStats.value.length) {
				systemData = appendData(systemData, systemStats.value, expectedInterval, 100)
				cache.set(ss_cache_key, systemData)
			}
			setSystemStats(systemData)
			// make new container stats
			let containerData = (cache.get(cs_cache_key) || []) as ChartData["containerData"]
			if (containerStats.status === "fulfilled" && containerStats.value.length) {
				containerData = appendData(containerData, makeContainerData(containerStats.value), expectedInterval, 100)
				cache.set(cs_cache_key, containerData)
			}
			setContainerData(containerData)
			// make new proxmox stats
			let pveData = (cache.get(ps_cache_key) || []) as ChartData["containerData"]
			if (pveStats.status === "fulfilled" && pveStats.value.length) {
				pveData = appendData(pveData, makePveData(pveStats.value), expectedInterval, 100)
				cache.set(ps_cache_key, pveData)
			}
			setPveData(pveData)
		})
	}, [system, chartTime, range])

	// keyboard navigation between systems
	// in tabs mode: arrow keys switch tabs, shift+arrow switches systems
	// in default mode: arrow keys switch systems
	useEffect(() => {
		if (!systems.length) {
			return
		}
		const handleKeyUp = (e: KeyboardEvent) => {
			if (
				e.target instanceof HTMLInputElement ||
				e.target instanceof HTMLTextAreaElement ||
				e.ctrlKey ||
				e.metaKey ||
				e.altKey
			) {
				return
			}

			const isLeft = e.key === "ArrowLeft" || e.key === "h"
			const isRight = e.key === "ArrowRight" || e.key === "l"
			if (!isLeft && !isRight) {
				return
			}

			// in tabs mode, plain arrows switch tabs, shift+arrows switch systems
			if (displayMode === "tabs") {
				if (!e.shiftKey) {
					// skip if focused in tablist (Radix handles it natively)
					if (e.target instanceof HTMLElement && e.target.closest('[role="tablist"]')) {
						return
					}
					const tabs = tabsRef.current
					const currentIdx = tabs.indexOf(activeTab)
					const nextIdx = isLeft ? (currentIdx - 1 + tabs.length) % tabs.length : (currentIdx + 1) % tabs.length
					setActiveTab(tabs[nextIdx])
					return
				}
			} else if (e.shiftKey) {
				return
			}

			const currentIndex = systems.findIndex((s) => s.id === id)
			if (currentIndex === -1 || systems.length <= 1) {
				return
			}
			if (isLeft) {
				const prevIndex = (currentIndex - 1 + systems.length) % systems.length
				persistChartTime.current = true
				setActiveTabRaw("core")
				setMountedTabs(new Set(["core"]))
				return navigate(getPagePath($router, "system", { id: systems[prevIndex].id }))
			}
			if (isRight) {
				const nextIndex = (currentIndex + 1) % systems.length
				persistChartTime.current = true
				setActiveTabRaw("core")
				setMountedTabs(new Set(["core"]))
				return navigate(getPagePath($router, "system", { id: systems[nextIndex].id }))
			}
		}
		return listen(document, "keyup", handleKeyUp)
	}, [id, systems, displayMode, activeTab])

	// derived values
	const isLongerChart = !["1m", "1h"].includes(chartTime)
	const showMax = maxValues && isLongerChart
	const dataEmpty = !chartLoading && chartData.systemStats?.length === 0
	const lastGpus = systemStats.at(-1)?.stats?.g
	const isPodman = details?.podman ?? system.info?.p ?? false

	let hasGpuData = false
	let hasGpuEnginesData = false
	let hasGpuPowerData = false

	if (lastGpus) {
		hasGpuData = Object.keys(lastGpus).length > 0
		for (let i = 0; i < systemStats.length && (!hasGpuEnginesData || !hasGpuPowerData); i++) {
			const gpus = systemStats[i].stats?.g
			if (!gpus) continue
			for (const id in gpus) {
				if (!hasGpuEnginesData && gpus[id].e !== undefined) {
					hasGpuEnginesData = true
				}
				if (!hasGpuPowerData && (gpus[id].p !== undefined || gpus[id].pp !== undefined)) {
					hasGpuPowerData = true
				}
				if (hasGpuEnginesData && hasGpuPowerData) break
			}
		}
	}

	return {
		system,
		systemStats,
		containerData,
		chartData,
		containerChartConfigs,
		pveData,
		pveChartConfigs,
		details,
		grid,
		setGrid,
		displayMode,
		setDisplayMode,
		chartSync,
		setChartSync,
		activeTab,
		setActiveTab,
		mountedTabs,
		tabsRef,
		maxValues,
		isLongerChart,
		showMax,
		dataEmpty,
		isPodman,
		lastGpus,
		hasGpuData,
		hasGpuEnginesData,
		hasGpuPowerData,
	}
}
