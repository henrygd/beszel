/** biome-ignore-all lint/security/noDangerouslySetInnerHtml: HTML is generated locally by Shiki */
import { memo } from "react"

// React rewrites innerHTML whenever the dangerouslySetInnerHTML object changes, even if the
// HTML is the same. Memoize on the string so unrelated updates preserve text selection.
export const HighlightedHtml = memo(function HighlightedHtml({ html }: { html: string }) {
	return <div dangerouslySetInnerHTML={{ __html: html }} />
})
