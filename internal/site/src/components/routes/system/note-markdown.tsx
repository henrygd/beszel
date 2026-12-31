import Markdown, { type MarkdownToJSX } from "markdown-to-jsx/react"
import { cn } from "@/lib/utils"

const options: MarkdownToJSX.Options = {
	disableParsingRawHTML: true,
	forceBlock: true,
	// otherwise a leading `---` block with `key: value` lines is hidden
	disableFrontmatter: true,
	overrides: {
		a: { props: { target: "_blank", rel: "noopener noreferrer" } },
	},
}

/** Renders note content. Raw HTML is shown as text and unsafe link protocols are dropped. */
export default function NoteMarkdown({ content, className }: { content: string; className?: string }) {
	return (
		<div dir="auto" className={cn("note-markdown", className)}>
			<Markdown options={options}>{content}</Markdown>
		</div>
	)
}
