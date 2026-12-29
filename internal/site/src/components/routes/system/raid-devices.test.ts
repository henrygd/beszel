import { expect, mock, spyOn, test } from "bun:test"
import PocketBase from "pocketbase"
import { watchRaidDevices } from "./raid-devices"
import type { RaidDevice } from "./raid-status"

const md0: RaidDevice = { id: "md0", name: "/dev/md0", type: "mdraid", system: "sys", state: "PASSED" }

function setup() {
	const pb = new PocketBase()
	const devices = pb.collection<RaidDevice>("smart_devices")
	const unsubscribe = mock(async () => {})
	const subscribe = spyOn(devices, "subscribe").mockResolvedValue(unsubscribe)
	const list = spyOn(devices, "getFullList").mockResolvedValue([md0])
	const publish = mock((_rows: RaidDevice[]) => {})
	const start = () => watchRaidDevices(pb, "sys", publish)
	return { subscribe, list, publish, unsubscribe, start }
}

test("a stale snapshot cannot undo a failure or deletion, and devices leaving scope disappear", async () => {
	const { subscribe, list, publish, start } = setup()
	const md1 = { ...md0, id: "md1" }
	const snapshot = Promise.withResolvers<RaidDevice[]>()
	list.mockReturnValue(snapshot.promise)
	const stop = start()
	expect(list).not.toHaveBeenCalled()
	await Promise.resolve()
	expect(list).toHaveBeenCalledTimes(1)
	const [, emit, options] = subscribe.mock.calls[0]
	expect(options?.filter).toBeUndefined()
	const failed = { ...md0, state: "FAILED" }
	emit({ action: "update", record: failed })
	emit({ action: "delete", record: md1 })
	expect(publish).not.toHaveBeenCalled()
	snapshot.resolve([md0, md1])
	await snapshot.promise
	expect(publish).toHaveBeenCalledTimes(1)
	expect(publish).toHaveBeenCalledWith([failed])

	emit({ action: "update", record: { ...md0, system: "other" } })
	expect(publish).toHaveBeenLastCalledWith([])
	emit({ action: "create", record: md1 })
	expect(publish).toHaveBeenLastCalledWith([md1])
	emit({ action: "update", record: { ...md1, type: "sat" } })
	expect(publish).toHaveBeenLastCalledWith([])
	stop()
})

test("leaving before subscription completes releases it without fetching the previous system", async () => {
	const { start, list, unsubscribe, publish } = setup()
	const stop = start()
	stop()
	await Promise.resolve()
	expect(unsubscribe).toHaveBeenCalledTimes(1)
	expect(list).not.toHaveBeenCalled()
	expect(publish).not.toHaveBeenCalled()
})

test("leaving during the fetch ignores late events and the previous system's response", async () => {
	const { start, subscribe, list, unsubscribe, publish } = setup()
	const stop = start()
	await Promise.resolve()
	expect(list).toHaveBeenCalledTimes(1)
	stop()
	subscribe.mock.calls[0][1]({ action: "create", record: md0 })
	await Promise.resolve()
	expect(unsubscribe).toHaveBeenCalledTimes(1)
	expect(publish).not.toHaveBeenCalled()
})

test("a failed subscription still loads the snapshot", async () => {
	const { start, subscribe, publish } = setup()
	subscribe.mockRejectedValue(new Error("offline"))
	const log = spyOn(console, "error").mockImplementation(() => {})
	const stop = start()
	try {
		await Promise.resolve()
		await Promise.resolve()
		expect(publish).toHaveBeenCalledWith([md0])
	} finally {
		stop()
		log.mockRestore()
	}
})
