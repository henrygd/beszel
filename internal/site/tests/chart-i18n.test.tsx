import { beforeEach, describe, expect, mock, test } from "bun:test"
import { renderToStaticMarkup } from "react-dom/server"
import type { ChartData, GPUData, NetworkMonitorRecord, SystemRecord, SystemStatsRecord } from "../src/types"

const seenMessages: string[] = []
let activeTranslations: Record<string, string> = {}

/**
 * Reconstructs Lingui tagged-template / descriptor calls into a message key + named/indexed
 * placeholders so tests can exercise full-phrase translations and reordering without the SWC macro plugin.
 */
function translate(value: string | TemplateStringsArray | { message: string }, ...exprs: unknown[]): string {
	if (typeof value === "string") {
		seenMessages.push(value)
		return activeTranslations[value] ?? value
	}
	if (!Array.isArray(value) && typeof value === "object" && "message" in value) {
		seenMessages.push(value.message)
		return activeTranslations[value.message] ?? value.message
	}
	const strings = value as TemplateStringsArray
	let template = ""
	const params: Record<string, unknown> = {}
	for (let i = 0; i < strings.length; i++) {
		template += strings[i]
		if (i < exprs.length) {
			const expr = exprs[i]
			if (expr && typeof expr === "object" && !Array.isArray(expr)) {
				const [key, val] = Object.entries(expr)[0]
				template += `{${key}}`
				params[key] = val
			} else {
				const key = String(i)
				template += `{${key}}`
				params[key] = expr
			}
		}
	}
	seenMessages.push(template)
	const translated = activeTranslations[template] ?? template
	return translated.replace(/\{([^}]+)\}/g, (_, k) => String(params[k] ?? ""))
}

// lib/api needs a browser and the lingui macro transform, and chart-card / alerts only need stubs here
mock.module("../src/lib/api", () => ({
	pb: { authStore: { isValid: false, record: null }, collection: () => ({}) },
	queueUserSettings: mock(),
}))

mock.module("@lingui/core/macro", () => ({
	t: translate,
	plural: (_count: number, forms: { other: string }) => forms.other,
}))

mock.module("@lingui/react/macro", () => ({
	Trans: ({ children }: { children?: unknown }) => children,
	useLingui: () => ({ t: translate }),
}))

const { DiskUsageChart, InodeUsageChart, DiskIOChart } = await import(
	"../src/components/routes/system/charts/disk-charts"
)
const { ZfsPoolUsageChart, ZfsPoolIOChart } = await import("../src/components/routes/system/charts/storage-pool-charts")
const { GpuCharts, GpuPowerChart } = await import("../src/components/routes/system/charts/gpu-charts")
const { BatteryChart } = await import("../src/components/routes/system/charts/sensor-charts")
const { ResponseChart, LossChart } = await import("../src/components/routes/system/charts/monitors-charts")
const { alertInfo } = await import("../src/lib/alerts")
const { BatteryState, SystemStatus } = await import("../src/lib/enums")

function makeChartData(stats: SystemStatsRecord["stats"]): ChartData {
	return {
		systemStats: [{ created: "2026-12-31T00:00:00Z", stats } as SystemStatsRecord],
		containerData: [],
		chartTime: "1h",
		orientation: "left",
		agentVersion: { major: 0, minor: 22, patch: 0 },
	}
}

function makeSystemData(stats: SystemStatsRecord["stats"], rdn?: string) {
	return {
		system: { id: "sys1", name: "node1", info: { rdn } } as SystemRecord,
		chartData: makeChartData(stats),
		grid: true,
		dataEmpty: false,
		showMax: false,
		isLongerChart: false,
		maxValues: false,
	} as never
}

const ukTranslations: Record<string, string> = {
	"Root Usage": "Використання кореня",
	"{0} Usage": "Використання {0}",
	"Disk usage of root": "Використання кореневого диска",
	"Disk usage of {extraFsName}": "Використання диска {extraFsName}",
	"Root Inodes": "Inode кореня",
	"{0} Inodes": "Inode {0}",
	"Inode usage of root": "Використання inode кореня",
	"Inode usage of {extraFsName}": "Використання inode на {extraFsName}",
	"Root I/O": "Читання/запис кореня",
	"{0} I/O": "Читання/запис: {0}",
	"Throughput of root": "Пропускна здатність кореня",
	"Throughput of {extraFsName}": "Пропускна здатність {extraFsName}",
	"{0} VRAM": "Відеопам'ять {0}",
	"{0} package": "Пакет {0}",
	"{0} — Response": "Відповідь — {0}",
	"api.example.com — Loss": "Втрати — api.example.com",
	"Current state: Charging": "Поточний стан: Заряджається",
	"System Down": "Система не працює",
	"Container Unhealthy": "Контейнер несправний",
}

beforeEach(() => {
	seenMessages.length = 0
	activeTranslations = ukTranslations
})

describe("chart and alert i18n full-phrase templates", () => {
	test("root disk charts use dedicated full-phrase root titles and subtitles without concatenation", () => {
		const systemData = makeSystemData({ d: 100, du: 50, it: 1000, iu: 100, dio: [10, 20] })
		const html = renderToStaticMarkup(
			<>
				<DiskUsageChart systemData={systemData} />
				<InodeUsageChart systemData={systemData} />
				<DiskIOChart systemData={systemData} />
			</>
		)

		expect(html).toContain("Використання кореня")
		expect(html).toContain("Використання кореневого диска")
		expect(html).toContain("Inode кореня")
		expect(html).toContain("Використання inode кореня")
		expect(html).toContain("Читання/запис кореня")
		expect(html).toContain("Пропускна здатність кореня")
		expect(seenMessages).not.toContain("Root")
		expect(seenMessages).not.toContain("Usage")
		expect(seenMessages).not.toContain("Inodes")
	})

	test("extra filesystem and custom root disk names use parameterized full templates", () => {
		const extraHtml = renderToStaticMarkup(
			<>
				<DiskUsageChart
					systemData={makeSystemData({ efs: { "/mnt/data": { d: 200, du: 80, it: 500, iu: 50, rb: 5, wb: 5 } } })}
					extraFsName="/mnt/data"
				/>
				<InodeUsageChart
					systemData={makeSystemData({ efs: { "/mnt/data": { d: 200, du: 80, it: 500, iu: 50, rb: 5, wb: 5 } } })}
					extraFsName="/mnt/data"
				/>
				<DiskIOChart
					systemData={makeSystemData({ efs: { "/mnt/data": { d: 200, du: 80, it: 500, iu: 50, rb: 5, wb: 5 } } })}
					extraFsName="/mnt/data"
				/>
			</>
		)

		expect(extraHtml).toContain("Використання /mnt/data")
		expect(extraHtml).toContain("Використання диска /mnt/data")
		expect(extraHtml).toContain("Inode /mnt/data")
		expect(extraHtml).toContain("Використання inode на /mnt/data")
		expect(extraHtml).toContain("Читання/запис: /mnt/data")
		expect(extraHtml).toContain("Пропускна здатність /mnt/data")

		seenMessages.length = 0
		const rdnHtml = renderToStaticMarkup(
			<DiskUsageChart systemData={makeSystemData({ d: 100, du: 50 }, "nvme0n1p2")} />
		)
		expect(rdnHtml).toContain("Використання nvme0n1p2")
		expect(rdnHtml).toContain("Використання диска nvme0n1p2")
		expect(seenMessages).not.toContain("Usage")
	})

	test("ZFS storage pool charts use full parameterized titles for usage and I/O", () => {
		const systemData = makeSystemData({
			z: { tank: { n: "tank", d: 1000, du: 400, rb: 10, wb: 20 } },
		})
		const html = renderToStaticMarkup(
			<>
				<ZfsPoolUsageChart systemData={systemData} poolName="tank" />
				<ZfsPoolIOChart systemData={systemData} poolName="tank" />
			</>
		)

		expect(html).toContain("Використання tank")
		expect(html).toContain("Читання/запис: tank")
		expect(seenMessages).not.toContain("Usage")
	})

	test("GPU usage, VRAM, and package power legend use full parameterized templates", () => {
		const gpus: Record<string, GPUData> = {
			"0": { n: "RTX 4090", u: 45, mt: 24000, mu: 8000, p: 150, pp: 170 },
		}
		const chartData = makeChartData({ g: gpus })
		const html = renderToStaticMarkup(
			<>
				<GpuPowerChart chartData={chartData} grid={true} dataEmpty={false} />
				<GpuCharts chartData={chartData} grid={true} dataEmpty={false} lastGpus={gpus} hasGpuEnginesData={false} />
			</>
		)

		expect(html).toContain("Використання RTX 4090")
		expect(html).toContain("Відеопам&#x27;ять RTX 4090")
		expect(html).not.toContain("RTX 4090 Usage")
		expect(html).not.toContain("RTX 4090 VRAM")
		expect(seenMessages).toContain("{0} package")
		expect(seenMessages).toContain("{0} Usage")
		expect(seenMessages).toContain("{0} VRAM")
	})

	test("Battery and monitor charts use parameterized titles and subtitles", () => {
		const chartData = makeChartData({ bat: [80, BatteryState.Charging] })
		const system = {
			id: "sys1",
			name: "laptop",
			status: SystemStatus.Up,
			info: { bat: [80, BatteryState.Charging] },
		} as unknown as SystemRecord

		const monitor = { id: "m1", name: "API", target: "api.example.com", resAvg1h: 12 } as NetworkMonitorRecord
		const monitorStats = [{ created: "2026-12-31T00:00:00Z", stats: { m1: { res_avg: 12, loss: 0 } } }]

		const html = renderToStaticMarkup(
			<>
				<BatteryChart chartData={chartData} grid={true} dataEmpty={false} maxValues={false} system={system} />
				<ResponseChart
					monitorStats={monitorStats as never}
					monitors={[monitor]}
					chartData={chartData}
					empty={false}
					titlePrefix="api.example.com"
				/>
				<LossChart
					monitorStats={monitorStats as never}
					monitors={[monitor]}
					chartData={chartData}
					empty={false}
					titlePrefix="api.example.com"
				/>
			</>
		)

		expect(html).toContain("Поточний стан: Заряджається")
		expect(html).toContain("Відповідь — api.example.com")
		expect(html).toContain("Втрати — api.example.com")
		expect(seenMessages).not.toContain("Current state")
		expect(seenMessages).not.toContain("Response")
		expect(seenMessages).not.toContain("Loss")
	})

	test("alert singleDesc returns full phrases instead of concatenated words", () => {
		expect(alertInfo.Status.singleDesc?.()).toBe("Система не працює")
		expect(alertInfo.ContainerHealth.singleDesc?.()).toBe("Контейнер несправний")
		expect(seenMessages).not.toContain("System")
		expect(seenMessages).not.toContain("Down")
		expect(seenMessages).not.toContain("Container")
		expect(seenMessages).not.toContain("Unhealthy")
	})
})
