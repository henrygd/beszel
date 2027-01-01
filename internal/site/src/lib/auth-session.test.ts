import { expect, test } from "bun:test"
import { clearExpiredAuthToken, preventAutoLogin } from "./auth-session"

const authStore = (token: string, isValid: boolean) => {
	let cleared = false
	return {
		token,
		isValid,
		clear: () => {
			cleared = true
		},
		get cleared() {
			return cleared
		},
	}
}

test("expired stored token is cleared at startup", () => {
	const store = authStore("expired-token", false)
	expect(clearExpiredAuthToken(store)).toBe(true)
	expect(store.cleared).toBe(true)
})

test("valid token and missing token are left alone", () => {
	const valid = authStore("valid-token", true)
	expect(clearExpiredAuthToken(valid)).toBe(false)
	expect(valid.cleared).toBe(false)

	const empty = authStore("", false)
	expect(clearExpiredAuthToken(empty)).toBe(false)
	expect(empty.cleared).toBe(false)
})

test("manual logout sets the auto-login prevention flag", () => {
	const items = new Map<string, string>()
	preventAutoLogin({ setItem: (key, value) => items.set(key, value) })
	expect(items.get("lo")).toBe("t")
})
