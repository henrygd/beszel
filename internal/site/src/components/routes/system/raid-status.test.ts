import { expect, test } from "bun:test"
import { applyRaidDevices, getRaidStatus, type RaidDevice } from "./raid-status"

function device(state: string, action?: string, completed?: string): Pick<RaidDevice, "state" | "attributes"> {
	const attributes: { n: string; v: number; rs: string }[] = []
	if (action !== undefined) attributes.push({ n: "SyncAction", v: 0, rs: action })
	if (completed !== undefined) attributes.push({ n: "SyncCompleted", v: 0, rs: completed })
	return { state, attributes }
}

function record(id: string, extra: Partial<RaidDevice> = {}): RaidDevice {
	return { id, system: "sys", name: `/dev/${id}`, state: "PASSED", type: "mdraid", ...extra }
}

test("PASSED is OK without progress", () => {
	expect(getRaidStatus(device("PASSED"))).toEqual({ label: "ok", variant: "success" })
})

test("rebuild actions are Rebuilding", () => {
	for (const action of ["resync", "recover", "reshape"]) {
		expect(getRaidStatus(device("WARNING", action)).label).toBe("rebuilding")
	}
})

test("check, repair and other warnings are Degraded", () => {
	expect(getRaidStatus(device("WARNING", "check")).label).toBe("degraded")
	expect(getRaidStatus(device("WARNING", "repair")).label).toBe("degraded")
	expect(getRaidStatus(device("WARNING", "idle")).label).toBe("degraded")
	expect(getRaidStatus(device("WARNING", undefined, "10 / 100")).label).toBe("degraded")
})

test("FAILED wins over an active rebuild and hides progress", () => {
	expect(getRaidStatus(device("FAILED", "resync", "10 / 100"))).toEqual({ label: "failed", variant: "danger" })
})

test("missing sync progress is omitted", () => {
	expect(getRaidStatus(device("WARNING", "resync")).progress).toBeUndefined()
	expect(getRaidStatus(device("WARNING", "resync", "none")).progress).toBeUndefined()
	expect(getRaidStatus(device("WARNING", "resync", "")).progress).toBeUndefined()
})

test("sector fraction rounds and clamps", () => {
	expect(getRaidStatus(device("WARNING", "resync", "0 / 1000")).progress).toBe(0)
	expect(getRaidStatus(device("WARNING", "resync", "10 / 300")).progress).toBe(3)
	expect(getRaidStatus(device("WARNING", "resync", "42 / 100")).progress).toBe(42)
	expect(getRaidStatus(device("WARNING", "resync", "100 / 100")).progress).toBe(100)
	expect(getRaidStatus(device("WARNING", "resync", "150 / 100")).progress).toBe(100)
})

test("bad progress text is ignored", () => {
	expect(getRaidStatus(device("WARNING", "resync", "10abc / 100")).progress).toBeUndefined()
	expect(getRaidStatus(device("WARNING", "resync", "-1 / 100")).progress).toBeUndefined()
	expect(getRaidStatus(device("WARNING", "resync", "1 / 0")).progress).toBeUndefined()
	expect(getRaidStatus(device("WARNING", "resync", "9007199254740993 / 9007199254740994")).progress).toBeUndefined()
})

test("percent fixture is accepted", () => {
	expect(getRaidStatus(device("WARNING", "recover", "10%")).progress).toBe(10)
})

test("realtime keeps, updates and drops devices", () => {
	const initial = [record("md0")]
	const added = applyRaidDevices(initial, "create", record("md1"), "sys")
	expect(added.map((item) => item.id)).toEqual(["md1", "md0"])

	const updated = applyRaidDevices(added, "update", record("md0", { state: "WARNING" }), "sys")
	expect(updated.find((item) => item.id === "md0")?.state).toBe("WARNING")

	expect(applyRaidDevices(updated, "delete", record("md1"), "sys").map((item) => item.id)).toEqual(["md0"])
	expect(applyRaidDevices(updated, "update", record("md0", { type: "sat" }), "sys")).toEqual([record("md1")])
	expect(applyRaidDevices(updated, "update", record("md0", { system: "other" }), "sys").map((item) => item.id)).toEqual(
		["md1"]
	)
})
