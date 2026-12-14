import { expect, test } from "bun:test"
import { applyRaidDevices, getRaidStatus, type RaidDevice } from "./raid-status"

function device(
	state: string,
	action?: string,
	completed?: string,
	extra: { n: string; v: number; rv?: number; rs?: string }[] = []
): Pick<RaidDevice, "state" | "attributes"> {
	const attributes: { n: string; v: number; rv?: number; rs?: string }[] = [...extra]
	if (action !== undefined) attributes.push({ n: "SyncAction", v: 0, rs: action })
	if (completed !== undefined) attributes.push({ n: "SyncCompleted", v: 0, rs: completed })
	return { state, attributes }
}

function record(id: string, extra: Partial<RaidDevice> = {}): RaidDevice {
	return { id, system: "sys", name: `/dev/${id}`, state: "PASSED", type: "mdraid", ...extra }
}

test("PASSED is OK without sync activity", () => {
	expect(getRaidStatus(device("PASSED"))).toEqual({ health: "ok", variant: "success" })
})

test("UNKNOWN is not OK", () => {
	expect(getRaidStatus(device("UNKNOWN"))).toEqual({ health: "unknown", variant: "outline" })
	expect(getRaidStatus(device("")).health).toBe("unknown")
	expect(getRaidStatus(device("clear")).health).toBe("unknown")
})

test("health stays separate from a rebuild", () => {
	expect(getRaidStatus(device("PASSED", "resync", "42 / 100"))).toEqual({
		health: "ok",
		variant: "success",
		sync: "rebuilding",
		progress: 42,
	})
	expect(getRaidStatus(device("WARNING", "recover", "10 / 100"))).toMatchObject({
		health: "warning",
		variant: "warning",
		sync: "rebuilding",
		progress: 10,
	})
	expect(getRaidStatus(device("FAILED", "resync", "10 / 100"))).toMatchObject({
		health: "failed",
		variant: "danger",
		sync: "rebuilding",
		progress: 10,
	})
})

test("check and repair are activity, not a health change by themselves", () => {
	expect(getRaidStatus(device("PASSED", "check", "10 / 100"))).toMatchObject({
		health: "ok",
		sync: "checking",
		progress: 10,
	})
	expect(getRaidStatus(device("WARNING", "repair")).sync).toBe("repairing")
	expect(getRaidStatus(device("WARNING", "idle")).sync).toBeUndefined()
	expect(getRaidStatus(device("WARNING")).sync).toBeUndefined()
})

test("missing sync progress is omitted", () => {
	expect(getRaidStatus(device("WARNING", "resync")).progress).toBeUndefined()
	expect(getRaidStatus(device("WARNING", "resync", "none")).progress).toBeUndefined()
	expect(getRaidStatus(device("WARNING", "resync", "")).progress).toBeUndefined()
	expect(getRaidStatus(device("WARNING", "resync", "delayed")).progress).toBeUndefined()
	expect(getRaidStatus(device("WARNING", "resync", "42%")).progress).toBeUndefined()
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

test("level and member count come from stored attributes", () => {
	expect(
		getRaidStatus(
			device("PASSED", undefined, undefined, [
				{ n: "RaidLevel", v: 0, rs: "raid1" },
				{ n: "RaidDisks", v: 0, rv: 2 },
			])
		)
	).toMatchObject({ level: "raid1", members: 2 })
	expect(
		getRaidStatus(device("PASSED", undefined, undefined, [{ n: "RaidDisks", v: 0, rv: 0 }])).members
	).toBeUndefined()
})

test("member count excludes empty slots reported as degraded", () => {
	// QNAP: 32 reserved slots, 4 populated, so md reports degraded = 28
	expect(
		getRaidStatus(
			device("WARNING", "idle", undefined, [
				{ n: "RaidDisks", v: 0, rv: 32 },
				{ n: "Degraded", v: 0, rv: 28 },
			])
		).members
	).toBe(4)
	// RAID5 with one of four disks missing
	expect(
		getRaidStatus(
			device("WARNING", "recover", undefined, [
				{ n: "RaidDisks", v: 0, rv: 4 },
				{ n: "Degraded", v: 0, rv: 1 },
			])
		).members
	).toBe(3)
})

test("a clean array resyncing is a warning, not degraded", () => {
	expect(getRaidStatus(device("WARNING", "resync", "10 / 100"))).toMatchObject({
		health: "warning",
		sync: "rebuilding",
	})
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

test("realtime returns the same list when nothing changes", () => {
	const initial = [record("md0")]
	expect(applyRaidDevices(initial, "update", record("sda", { type: "sat" }), "sys")).toBe(initial)
	expect(applyRaidDevices(initial, "delete", record("md9"), "sys")).toBe(initial)
	expect(applyRaidDevices(initial, "update", record("md5", { system: "other" }), "sys")).toBe(initial)
})
