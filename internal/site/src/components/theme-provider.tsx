import { useStore } from "@nanostores/react"
import { subscribeKeys } from "nanostores"
import { createContext, useContext, useEffect, useState } from "react"
import { queueUserSettings } from "@/lib/api"
import { $authenticated, $userSettings } from "@/lib/stores"

export type Theme = "dark" | "light" | "system"
type ResolvedTheme = "dark" | "light"

type ThemeProviderProps = {
	children: React.ReactNode
	defaultTheme?: Theme
	storageKey?: string
}

type ThemeProviderState = {
	theme: Theme
	resolvedTheme: ResolvedTheme
	setTheme: (theme: Theme) => void
}

const initialState: ThemeProviderState = {
	theme: "system",
	resolvedTheme: "light",
	setTheme: () => null,
}

const ThemeProviderContext = createContext<ThemeProviderState>(initialState)

export function ThemeProvider({
	children,
	defaultTheme = "system",
	storageKey = "ui-theme",
	...props
}: ThemeProviderProps) {
	const [theme, setTheme] = useState<Theme>(() => (localStorage.getItem(storageKey) as Theme) || defaultTheme)
	const authenticated = useStore($authenticated)
	const [systemDark, setSystemDark] = useState(() => window.matchMedia("(prefers-color-scheme: dark)").matches)

	useEffect(() => {
		const media = window.matchMedia("(prefers-color-scheme: dark)")
		const onChange = (event: MediaQueryListEvent) => setSystemDark(event.matches)

		media.addEventListener("change", onChange)
		return () => media.removeEventListener("change", onChange)
	}, [])

	const resolvedTheme = theme === "system" ? (systemDark ? "dark" : "light") : theme

	useEffect(() => {
		const root = window.document.documentElement

		root.classList.remove("light", "dark")
		root.classList.add(resolvedTheme)
	}, [resolvedTheme])

	// Apply the saved theme once per login. Later store updates are ignored so that
	// the response to an older save can't undo a newer selection.
	useEffect(() => {
		if (!authenticated) {
			return
		}
		let applied = false
		return subscribeKeys($userSettings, ["theme"], ({ theme: savedTheme }) => {
			if (!applied && savedTheme) {
				applied = true
				localStorage.setItem(storageKey, savedTheme)
				setTheme(savedTheme)
			}
		})
	}, [authenticated, storageKey])

	const value = {
		theme,
		resolvedTheme,
		setTheme: (theme: Theme) => {
			localStorage.setItem(storageKey, theme)
			setTheme(theme)
			// local storage alone is lost in private windows and on other devices
			if (authenticated) {
				$userSettings.setKey("theme", theme)
				queueUserSettings({ theme })
			}
		},
	}

	return (
		<ThemeProviderContext.Provider {...props} value={value}>
			{children}
		</ThemeProviderContext.Provider>
	)
}

export const useTheme = () => useContext(ThemeProviderContext)
