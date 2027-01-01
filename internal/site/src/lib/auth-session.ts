/** Minimal shape of the PocketBase auth store used here. */
export interface AuthStoreLike {
	token: string
	isValid: boolean
	clear: () => void
}

/**
 * Drop a stored token that is no longer valid (e.g. expired) before any
 * request is made. PocketBase rejects every request carrying an invalid
 * token, including the login page's public ones, which breaks OAuth
 * auto-login. Returns whether a token was cleared.
 */
export function clearExpiredAuthToken(authStore: AuthStoreLike): boolean {
	if (authStore.token && !authStore.isValid) {
		authStore.clear()
		return true
	}
	return false
}

/** Prevent OAuth auto-login after a manual logout. */
export function preventAutoLogin(storage: Pick<Storage, "setItem">) {
	storage.setItem("lo", "t")
}
