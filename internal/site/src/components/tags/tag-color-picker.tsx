import { Trans, useLingui } from "@lingui/react/macro"
import { useId } from "react"
import { type TagColor, tagColorNames, tagSwatchClass } from "@/lib/tags"
import { cn } from "@/lib/utils"

const optionClass =
	"relative cursor-pointer rounded-full ring-offset-2 ring-offset-background has-checked:ring-2 has-checked:ring-foreground/70 has-focus-visible:ring-2 has-focus-visible:ring-ring"

/** Radio buttons to pick a tag color, or null for an automatic one */
export function TagColorPicker({
	value,
	onChange,
	"aria-labelledby": labelledBy,
}: {
	value: TagColor | null
	onChange: (color: TagColor | null) => void
	"aria-labelledby": string
}) {
	const { t } = useLingui()
	const name = useId()
	const labels: Record<TagColor, string> = {
		red: t`Red`,
		orange: t`Orange`,
		yellow: t`Yellow`,
		green: t`Green`,
		teal: t`Teal`,
		sky: t`Sky blue`,
		indigo: t`Indigo`,
		purple: t`Purple`,
		pink: t`Pink`,
	}
	return (
		<div role="radiogroup" aria-labelledby={labelledBy} className="flex flex-wrap items-center gap-2">
			<label className={cn(optionClass, "bg-muted px-2.5 text-xs font-medium leading-5")}>
				<input type="radio" name={name} className="sr-only" checked={value === null} onChange={() => onChange(null)} />
				<Trans comment="Automatic tag color">Auto</Trans>
			</label>
			{tagColorNames.map((color) => (
				<label key={color} title={labels[color]} className={cn(optionClass, "size-5", tagSwatchClass(color))}>
					<input
						type="radio"
						name={name}
						className="sr-only"
						aria-label={labels[color]}
						checked={value === color}
						onChange={() => onChange(color)}
					/>
				</label>
			))}
		</div>
	)
}
