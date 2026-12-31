import { Trans, useLingui } from "@lingui/react/macro"
import { ArrowLeftIcon, ChevronRightIcon, NotebookPenIcon, PenBoxIcon, PlusIcon, Trash2Icon } from "lucide-react"
import { type FormEvent, lazy, Suspense, useEffect, useId, useState } from "react"
import Spinner from "@/components/spinner"
import {
	AlertDialog,
	AlertDialogAction,
	AlertDialogCancel,
	AlertDialogContent,
	AlertDialogDescription,
	AlertDialogFooter,
	AlertDialogHeader,
	AlertDialogTitle,
} from "@/components/ui/alert-dialog"
import { Button, buttonVariants } from "@/components/ui/button"
import { IconButton } from "@/components/ui/icon-button"
import { Input } from "@/components/ui/input"
import { Label } from "@/components/ui/label"
import {
	Sheet,
	SheetContent,
	SheetDescription,
	SheetFooter,
	SheetHeader,
	SheetTitle,
	SheetTrigger,
} from "@/components/ui/sheet"
import { Tabs, TabsContent, TabsList, TabsTrigger } from "@/components/ui/tabs"
import { Textarea } from "@/components/ui/textarea"
import { toast } from "@/components/ui/use-toast"
import { pb } from "@/lib/api"
import { formatShortDate } from "@/lib/utils"
import type { SystemNoteRecord, SystemRecord } from "@/types"

// loaded on first use so the system page doesn't pull in the markdown parser
const NoteMarkdown = lazy(() => import("./note-markdown"))

/** Note being written. It has no id until it is saved for the first time. */
type NoteDraft = Pick<SystemNoteRecord, "title" | "content"> & { id?: string }

const notesCollection = () => pb.collection<SystemNoteRecord>("system_notes")

const byUpdatedDesc = (a: SystemNoteRecord, b: SystemNoteRecord) => b.updated.localeCompare(a.updated)

/** Button that opens a sheet with the user's own markdown notes about a system. */
export default function NotesSheet({ system }: { system: SystemRecord }) {
	const { t } = useLingui()
	const [open, setOpen] = useState(false)
	const [notes, setNotes] = useState<SystemNoteRecord[]>()
	const [loadError, setLoadError] = useState("")
	const [activeId, setActiveId] = useState("")
	// kept here rather than in the editor so closing the sheet doesn't lose unsaved text
	const [draft, setDraft] = useState<NoteDraft | null>(null)
	const [deleteOpen, setDeleteOpen] = useState(false)

	useEffect(() => {
		if (!open) {
			return
		}
		let cancelled = false
		setLoadError("")
		notesCollection()
			.getFullList({
				filter: pb.filter("system = {:system}", { system: system.id }),
				fields: "id,title,content,updated",
				sort: "-updated",
			})
			.then((records) => !cancelled && setNotes(records))
			.catch((err) => !cancelled && setLoadError(err?.message || t`Failed to load notes`))
		return () => {
			cancelled = true
		}
	}, [open, system.id])

	const activeNote = notes?.find((note) => note.id === activeId)

	async function saveNote({ id, title, content }: NoteDraft) {
		try {
			const data = { title: title.trim(), content }
			const saved = id
				? await notesCollection().update(id, data)
				: await notesCollection().create({ ...data, system: system.id, user: pb.authStore.record?.id })
			setNotes((current = []) => [saved, ...current.filter((note) => note.id !== saved.id)].sort(byUpdatedDesc))
			setActiveId(saved.id)
			setDraft(null)
		} catch (err) {
			toast({ variant: "destructive", title: t`Failed to save note`, description: (err as Error).message })
		}
	}

	async function deleteNote(id: string) {
		try {
			await notesCollection().delete(id)
			setNotes((current) => current?.filter((note) => note.id !== id))
			setActiveId("")
		} catch (err) {
			toast({ variant: "destructive", title: t`Failed to delete note`, description: (err as Error).message })
		}
	}

	function renderList() {
		if (!notes) {
			return (
				<div className="relative flex-1">
					<Spinner msg={loadError || undefined} />
				</div>
			)
		}
		return (
			<>
				<div className="flex-1 overflow-auto p-4 flex flex-col gap-2.5">
					{notes.length === 0 && (
						<p className="m-auto text-sm text-muted-foreground">
							<Trans>No notes yet.</Trans>
						</p>
					)}
					{notes.map((note) => (
						<button
							key={note.id}
							type="button"
							onClick={() => setActiveId(note.id)}
							className="flex items-center gap-3 rounded-lg border bg-card p-3 text-start transition-colors hover:bg-accent/60 focus-visible:outline-hidden focus-visible:ring-2 focus-visible:ring-ring"
						>
							<div className="min-w-0 flex-1">
								<div dir="auto" className="truncate text-sm font-medium">
									{note.title}
								</div>
								<div className="mt-1 text-xs text-muted-foreground">{formatShortDate(note.updated)}</div>
							</div>
							<ChevronRightIcon className="size-4 shrink-0 text-muted-foreground rtl:rotate-180" />
						</button>
					))}
				</div>
				<SheetFooter className="border-t">
					<Button onClick={() => setDraft({ title: "", content: "" })}>
						<PlusIcon className="me-1.5 size-4" />
						<Trans>New note</Trans>
					</Button>
				</SheetFooter>
			</>
		)
	}

	function renderNote(note: SystemNoteRecord) {
		return (
			<>
				<div className="flex items-center gap-1 px-4 pt-3">
					<Button variant="ghost" size="sm" className="-ms-2 me-auto" onClick={() => setActiveId("")}>
						<ArrowLeftIcon className="me-1.5 size-4 rtl:rotate-180" />
						<Trans>All notes</Trans>
					</Button>
					<IconButton
						label={t`Edit`}
						onClick={() => setDraft({ id: note.id, title: note.title, content: note.content })}
					>
						<PenBoxIcon className="size-4" />
					</IconButton>
					<IconButton label={t`Delete`} onClick={() => setDeleteOpen(true)}>
						<Trash2Icon className="size-4" />
					</IconButton>
				</div>
				<div className="flex-1 overflow-auto p-4">
					<h2 dir="auto" className="text-xl font-semibold wrap-anywhere">
						{note.title}
					</h2>
					<p className="mt-1 mb-4 text-xs text-muted-foreground">{formatShortDate(note.updated)}</p>
					<Suspense>
						<NoteMarkdown content={note.content} />
					</Suspense>
				</div>
				<AlertDialog open={deleteOpen} onOpenChange={setDeleteOpen}>
					<AlertDialogContent>
						<AlertDialogHeader>
							<AlertDialogTitle>
								<Trans>Are you sure you want to delete {{ name: note.title }}?</Trans>
							</AlertDialogTitle>
							<AlertDialogDescription>
								<Trans>This action cannot be undone.</Trans>
							</AlertDialogDescription>
						</AlertDialogHeader>
						<AlertDialogFooter>
							<AlertDialogCancel>
								<Trans>Cancel</Trans>
							</AlertDialogCancel>
							<AlertDialogAction
								className={buttonVariants({ variant: "destructive" })}
								onClick={() => deleteNote(note.id)}
							>
								<Trans>Continue</Trans>
							</AlertDialogAction>
						</AlertDialogFooter>
					</AlertDialogContent>
				</AlertDialog>
			</>
		)
	}

	return (
		<Sheet open={open} onOpenChange={setOpen}>
			<SheetTrigger asChild>
				<IconButton label={t`Notes`} variant="outline" size="icon" className="shrink-0">
					<NotebookPenIcon className="size-4.5" />
				</IconButton>
			</SheetTrigger>
			<SheetContent className="w-full sm:max-w-2xl gap-0">
				<SheetHeader className="border-b">
					<SheetTitle>
						<Trans>Notes</Trans>
					</SheetTitle>
					<SheetDescription>
						<Trans>Your notes for {{ name: system.name }}. They are not shared with other users.</Trans>
					</SheetDescription>
				</SheetHeader>
				{draft ? (
					<NoteEditor draft={draft} setDraft={setDraft} onSave={saveNote} />
				) : activeNote ? (
					renderNote(activeNote)
				) : (
					renderList()
				)}
			</SheetContent>
		</Sheet>
	)
}

function NoteEditor({
	draft,
	setDraft,
	onSave,
}: {
	draft: NoteDraft
	setDraft: (draft: NoteDraft | null) => void
	onSave: (draft: NoteDraft) => Promise<void>
}) {
	const { t } = useLingui()
	const id = useId()
	const [saving, setSaving] = useState(false)

	async function handleSubmit(e: FormEvent) {
		e.preventDefault()
		if (saving) {
			return
		}
		setSaving(true)
		await onSave(draft)
		setSaving(false)
	}

	return (
		<form onSubmit={handleSubmit} className="flex min-h-0 flex-1 flex-col">
			<div className="flex min-h-0 flex-1 flex-col gap-4 overflow-auto p-4">
				<div className="grid gap-2">
					<Label htmlFor={`${id}-title`}>
						<Trans>Title</Trans>
					</Label>
					<Input
						id={`${id}-title`}
						dir="auto"
						value={draft.title}
						onChange={(e) => setDraft({ ...draft, title: e.target.value })}
						// matches the limits of the system_notes collection
						maxLength={200}
						pattern=".*\S.*"
						disabled={saving}
						autoFocus={!draft.id}
						autoComplete="off"
						required
					/>
				</div>
				<Tabs defaultValue="edit" className="flex min-h-60 flex-1 flex-col">
					<TabsList className="self-start">
						<TabsTrigger value="edit">
							<Trans>Edit</Trans>
						</TabsTrigger>
						<TabsTrigger value="preview">
							<Trans>Preview</Trans>
						</TabsTrigger>
					</TabsList>
					<TabsContent value="edit" className="min-h-0 flex-1">
						<Textarea
							dir="auto"
							aria-label={t`Content`}
							value={draft.content}
							onChange={(e) => setDraft({ ...draft, content: e.target.value })}
							onKeyDown={(e) => {
								if (e.key === "Enter" && (e.ctrlKey || e.metaKey)) {
									e.preventDefault()
									e.currentTarget.form?.requestSubmit()
								}
							}}
							maxLength={50_000}
							disabled={saving}
							placeholder={t`Markdown is supported`}
							className="h-full resize-none bg-card font-mono"
						/>
					</TabsContent>
					<TabsContent value="preview" className="min-h-0 flex-1 overflow-auto rounded-md border bg-card px-3 py-2">
						<Suspense>
							<NoteMarkdown content={draft.content} />
						</Suspense>
					</TabsContent>
				</Tabs>
			</div>
			<SheetFooter className="flex-row justify-end border-t">
				<Button type="button" variant="outline" disabled={saving} onClick={() => setDraft(null)}>
					<Trans>Cancel</Trans>
				</Button>
				<Button type="submit" disabled={saving}>
					<Trans>Save</Trans>
				</Button>
			</SheetFooter>
		</form>
	)
}
