/** Number of hues to pick from. More than this are hard to tell apart, so they get reused. */
const CONTAINER_HUES = 24
/** Lightness offsets that neighboring hues rotate through, because they look alike at the same lightness */
const CONTAINER_SHADES = ["0%", "15%", "-10%"]

/** FNV-1a hash with extra mixing, so similar names like `app-1` and `app-2` get unrelated values */
function hashName(name: string) {
	let hash = 0x811c9dc5
	for (let i = 0; i < name.length; i++) {
		hash = Math.imul(hash ^ name.charCodeAt(i), 0x01000193)
	}
	hash = Math.imul(hash ^ (hash >>> 16), 0x85ebca6b)
	return (hash ^ (hash >>> 13)) >>> 0
}

function getSlotColor(slot: number) {
	const hue = (slot * 360) / CONTAINER_HUES
	const shade = CONTAINER_SHADES[slot % CONTAINER_SHADES.length]
	return `hsl(${hue}, var(--chart-saturation), calc(var(--chart-lightness) + ${shade}))`
}

/**
 * Picks a color for each container from its name, so adding or removing containers rarely changes
 * the others. If a hue is already taken, the container gets the next free one.
 * @param recordCounts - Number of records each container appears in. Containers with the most
 * records pick first, so temporary ones don't take the colors of long-running ones.
 */
export function getContainerColors(recordCounts: Map<string, number>) {
	const names = [...recordCounts].sort(([a, aCount], [b, bCount]) => bCount - aCount || (a < b ? -1 : 1))
	const used = new Set<number>()
	const colors = new Map<string, string>()
	for (const [name] of names) {
		if (used.size === CONTAINER_HUES) {
			used.clear()
		}
		let slot = hashName(name) % CONTAINER_HUES
		while (used.has(slot)) {
			slot = (slot + 1) % CONTAINER_HUES
		}
		used.add(slot)
		colors.set(name, getSlotColor(slot))
	}
	return colors
}
