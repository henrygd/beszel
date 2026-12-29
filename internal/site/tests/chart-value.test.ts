import { describe, expect, mock, test } from "bun:test"
import type { UserSettings } from "../src/types"

// lib/api needs a browser and the lingui macro transform, and stores only uses pb for the auth record
mock.module("../src/lib/api", () => ({
	pb: { authStore: { isValid: false, record: null } },
	queueUserSettings: mock(),
}))

const { $maxValues, $userSettings, hydrateUserSettings } = await import("../src/lib/stores")

describe("remembered chart value", () => {
	test("shows max values when max was saved", () => {
		hydrateUserSettings({ chartValue: "max", emails: [] } as UserSettings)
		expect($maxValues.get()).toBe(true)
	})

	test("shows average values when average or nothing was saved", () => {
		hydrateUserSettings({ chartValue: "avg", emails: [] } as UserSettings)
		expect($maxValues.get()).toBe(false)
		hydrateUserSettings({ emails: [] } as UserSettings)
		expect($maxValues.get()).toBe(false)
	})

	test("follows the choice made on a chart and ignores other settings", () => {
		hydrateUserSettings({ emails: [] } as UserSettings)
		$userSettings.setKey("chartValue", "max")
		$userSettings.setKey("grid", true)
		expect($maxValues.get()).toBe(true)
	})
})
