import { describe, expect, mock, test } from "bun:test"
import type { SystemRecord } from "../src/types"

// stores imports lib/api, which needs a browser
mock.module("../src/lib/api", () => ({
	pb: { authStore: { isValid: false, record: null } },
	queueUserSettings: mock(),
}))

const { $allSystemsById } = await import("../src/lib/stores")
const {
	$tags,
	addTags,
	cleanTag,
	MAX_TAG_LENGTH,
	MAX_TAGS,
	pickedTagColor,
	replaceTag,
	systemHasTag,
	tagColorClass,
	updateTagColors,
} = await import("../src/lib/tags")

const system = (id: string, name: string, tags?: string[] | null) => ({ id, name, tags }) as SystemRecord

describe("tagColorClass", () => {
	test("is the same for every spelling of a tag", () => {
		expect(tagColorClass("Prod")).toBe(tagColorClass("prod"))
		expect(tagColorClass("Prod")).toBe(tagColorClass("PROD"))
	})

	test("spreads tags over several colors", () => {
		const colors = new Set(
			["prod", "dev", "staging", "eu", "us", "db", "web", "backup"].map((tag) => tagColorClass(tag))
		)
		expect(colors.size).toBeGreaterThan(3)
	})

	test("uses the picked color", () => {
		expect(tagColorClass("prod", "teal")).toContain("teal")
		expect(tagColorClass("prod", null)).toBe(tagColorClass("prod"))
	})
})

describe("pickedTagColor", () => {
	test("ignores case", () => {
		expect(pickedTagColor("Prod", { prod: "teal" })).toBe("teal")
	})

	test("is null without a color, or with an unknown one", () => {
		expect(pickedTagColor("prod")).toBeNull()
		expect(pickedTagColor("prod", { dev: "teal" })).toBeNull()
		expect(pickedTagColor("prod", { prod: "mauve" as "teal" })).toBeNull()
		// names that exist on every object
		expect(pickedTagColor("constructor", {})).toBeNull()
	})
})

describe("updateTagColors", () => {
	test("sets and clears the color of a tag", () => {
		expect(updateTagColors(undefined, null, "Prod", "teal")).toEqual({ prod: "teal" })
		expect(updateTagColors({ prod: "teal", dev: "red" }, "Prod", "Prod", null)).toEqual({ dev: "red" })
	})

	test("moves the color of a renamed tag", () => {
		expect(updateTagColors({ old: "teal" }, "old", "new", "teal")).toEqual({ new: "teal" })
	})

	test("drops the color of a deleted tag", () => {
		expect(updateTagColors({ old: "teal", dev: "red" }, "Old", null, null)).toEqual({ dev: "red" })
	})
})

test("cleanTag trims and collapses whitespace", () => {
	expect(cleanTag("  eu   west ")).toBe("eu west")
})

test("systemHasTag ignores case and missing tags", () => {
	expect(systemHasTag(system("a", "a", ["Prod"]), "prod")).toBe(true)
	expect(systemHasTag(system("a", "a", null), "prod")).toBe(false)
})

test("$tags merges spellings, counts systems and sorts by name", () => {
	$allSystemsById.set({
		b: system("b", "beta", ["prod", "web"]),
		a: system("a", "alpha", ["Prod"]),
		c: system("c", "gamma", null),
	})
	expect($tags.get()).toEqual([
		// the spelling on the first system by name wins
		{ name: "Prod", systemIds: ["a", "b"] },
		{ name: "web", systemIds: ["b"] },
	])
})

test("$tags sorts numbers in tags in numeric order", () => {
	$allSystemsById.set({ a: system("a", "alpha", ["rack-10", "rack-2", "rack-1"]) })
	expect($tags.get().map(({ name }) => name)).toEqual(["rack-1", "rack-2", "rack-10"])
})

describe("addTags", () => {
	const allTags = [{ name: "Prod", systemIds: ["a"] }]

	test("cleans tags and drops empty ones and duplicates", () => {
		expect(addTags(["web"], [" eu  west ", "", "WEB", "db", "db"], allTags)).toEqual(["web", "eu west", "db"])
	})

	test("uses the spelling of an existing tag", () => {
		expect(addTags([], ["prod"], allTags)).toEqual(["Prod"])
	})

	test("limits the length of each tag and the number of tags", () => {
		expect(addTags([], ["é".repeat(MAX_TAG_LENGTH + 5)], [])).toEqual(["é".repeat(MAX_TAG_LENGTH)])
		const many = Array.from({ length: MAX_TAGS + 5 }, (_, i) => `tag${i}`)
		expect(addTags([], many, [])).toEqual(many.slice(0, MAX_TAGS))
	})
})

describe("replaceTag", () => {
	test("renames in place", () => {
		expect(replaceTag(["a", "old", "b"], "old", "new")).toEqual(["a", "new", "b"])
	})

	test("changes the spelling of a tag", () => {
		expect(replaceTag(["Prod"], "Prod", "prod")).toEqual(["prod"])
	})

	test("merges into an existing tag without duplicating it", () => {
		expect(replaceTag(["new", "a", "old"], "old", "new")).toEqual(["new", "a"])
	})

	test("adds a tag at the end", () => {
		expect(replaceTag(["a"], null, "new")).toEqual(["a", "new"])
		expect(replaceTag(["a", "New"], null, "new")).toEqual(["a", "new"])
	})

	test("removes a tag", () => {
		expect(replaceTag(["a", "Old"], "old", null)).toEqual(["a"])
	})

	test("leaves other tags alone", () => {
		expect(replaceTag(["a", "b"], "old", null)).toEqual(["a", "b"])
	})
})
