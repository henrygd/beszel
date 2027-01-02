import { beforeEach, expect, mock, test } from "bun:test"
import { renderToStaticMarkup } from "react-dom/server"

// Records each message as translators see it, with {} for placeholders.
const messages: string[] = []

function t(value: TemplateStringsArray | { message: string }, ...values: unknown[]): string {
	if ("message" in value) {
		messages.push(value.message)
		return value.message
	}
	messages.push(value.join("{}"))
	return String.raw({ raw: value }, ...values.map((v) => (v && typeof v === "object" ? Object.values(v)[0] : v)))
}

mock.module("../src/lib/api", () => ({
	pb: { authStore: { isValid: false, record: null }, collection: () => ({}) },
	queueUserSettings: mock(),
}))
mock.module("@lingui/core/macro", () => ({ t, plural: (_: number, forms: { other: string }) => forms.other }))
mock.module("@lingui/react/macro", () => ({
	Trans: ({ children }: { children?: unknown }) => children,
	useLingui: () => ({ t }),
}))

const { DiskUsageChart, InodeUsageChart, DiskIOChart } = await import(
	"../src/components/routes/system/charts/disk-charts"
)

function renderDiskCharts(rdn?: string) {
	const stats = { d: 100, du: 50, it: 1000, iu: 100, dio: [10, 20] }
	const systemData = {
		system: { info: { rdn } },
		chartData: { systemStats: [{ created: "2026-12-31T00:00:00Z", stats }], chartTime: "1h" },
		grid: true,
	} as never
	return renderToStaticMarkup(
		<>
			<DiskUsageChart systemData={systemData} />
			<InodeUsageChart systemData={systemData} />
			<DiskIOChart systemData={systemData} />
		</>
	)
}

beforeEach(() => {
	messages.length = 0
})

test("root disk charts use full phrases", () => {
	renderDiskCharts()
	expect(messages).toEqual(
		expect.arrayContaining([
			"Root Usage",
			"Disk usage of root",
			"Root Inodes",
			"Inode usage of root",
			"Root I/O",
			"Throughput of root",
		])
	)
	expect(messages).not.toContain("Root")
})

test("named disk charts keep the name as a placeholder", () => {
	const html = renderDiskCharts("Data")
	expect(messages).toEqual(expect.arrayContaining(["{} Usage", "{} Inodes", "{} I/O"]))
	expect(html).toContain("Data Usage")
	expect(html).toContain("Disk usage of Data")
})
