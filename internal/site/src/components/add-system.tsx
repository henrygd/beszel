import { Trans, useLingui } from "@lingui/react/macro"
import { useStore } from "@nanostores/react"
import { getPagePath } from "@nanostores/router"
import { ChevronDownIcon, ExternalLinkIcon } from "lucide-react"
import { memo, useEffect, useRef, useState } from "react"
import { Button } from "@/components/ui/button"
import {
	Dialog,
	DialogContent,
	DialogDescription,
	DialogFooter,
	DialogHeader,
	DialogTitle,
} from "@/components/ui/dialog"
import { Input } from "@/components/ui/input"
import { Label } from "@/components/ui/label"
import { Tabs, TabsContent, TabsList, TabsTrigger } from "@/components/ui/tabs"
import { isReadOnlyUser, pb } from "@/lib/api"
import { SystemStatus } from "@/lib/enums"
import { $publicKey } from "@/lib/stores"
import { $tags, addTags } from "@/lib/tags"
import { cn, generateToken, tokenMap, useBrowserStorage } from "@/lib/utils"
import type { SystemRecord } from "@/types"
import {
	copyDockerCompose,
	copyDockerRun,
	copyLinuxCommand,
	copyWindowsCommand,
	type DropdownItem,
	InstallDropdown,
} from "./install-dropdowns"
import { $router, basePath, Link, navigate } from "./router"
import { DropdownMenu, DropdownMenuTrigger } from "./ui/dropdown-menu"
import { AppleIcon, DockerIcon, FreeBsdIcon, TuxIcon, WindowsIcon } from "./ui/icons"
import { InputCopy } from "./ui/input-copy"
import { TagInput } from "./tags/tag-input"

// To avoid a refactor of the dialog, we will just keep this function as a "skeleton" for the actual dialog
export function AddSystemDialog({ open, setOpen }: { open: boolean; setOpen: (open: boolean) => void }) {
	const opened = useRef(false)
	if (open) {
		opened.current = true
	}

	if (isReadOnlyUser()) {
		return null
	}

	return (
		<Dialog open={open} onOpenChange={setOpen}>
			{opened.current && <SystemDialog setOpen={setOpen} />}
		</Dialog>
	)
}

/**
 * Token to be used for the next system.
 * Prevents token changing if user copies config, then closes dialog and opens again.
 */
let nextSystemToken: string | null = null

/**
 * SystemDialog component for adding or editing a system.
 * @param {Object} props - The component props.
 * @param {function} props.setOpen - Function to set the open state of the dialog.
 * @param {SystemRecord} [props.system] - Optional system record for editing an existing system.
 */
export const SystemDialog = ({ setOpen, system }: { setOpen: (open: boolean) => void; system?: SystemRecord }) => {
	const { t } = useLingui()
	const publicKey = useStore($publicKey)
	const port = useRef<HTMLInputElement>(null)
	const [hostValue, setHostValue] = useState(system?.host ?? "")
	const isUnixSocket = hostValue.startsWith("/")
	const [tab, setTab] = useBrowserStorage("as-tab", "docker")
	const [token, setToken] = useState(system?.token ?? "")
	const [tags, setTags] = useState<string[]>(system?.tags ?? [])

	useEffect(() => {
		;(async () => {
			// if no system, generate a new token
			if (!system) {
				nextSystemToken ||= generateToken()
				return setToken(nextSystemToken)
			}
			// if system exists,get the token from the fingerprint record
			if (tokenMap.has(system.id)) {
				return setToken(tokenMap.get(system.id)!)
			}
			const { token } = await pb.collection("fingerprints").getFirstListItem(`system = "${system.id}"`, {
				fields: "token",
			})
			tokenMap.set(system.id, token)
			setToken(token)
		})()
	}, [system?.id, nextSystemToken])

	async function handleSubmit(e: SubmitEvent) {
		e.preventDefault()
		const formData = new FormData(e.target as HTMLFormElement)
		const data = Object.fromEntries(formData) as Record<string, any>
		// text left in the tag input counts as a tag
		data.tags = addTags(tags, [data.newTag ?? ""], $tags.get())
		delete data.newTag
		try {
			setOpen(false)
			if (system) {
				// Don't send users on update, or other users of a shared system would be removed
				// Reconnect only if the address changed. It resets alerts and resumes paused systems.
				const addressChanged = data.host !== system.host || (!isUnixSocket && data.port !== String(system.port))
				if (addressChanged) {
					data.status = SystemStatus.Pending
				}
				await pb.collection("systems").update(system.id, data)
			} else {
				const createdSystem = await pb.collection("systems").create({
					...data,
					users: pb.authStore.record!.id,
				})
				await pb.collection("fingerprints").create({
					system: createdSystem.id,
					token,
				})
				// Reset the current token after successful system
				// creation so next system gets a new token
				nextSystemToken = null
			}
			navigate(basePath)
		} catch (e) {
			console.error(e)
		}
	}

	return (
		<DialogContent
			className="w-[90%] sm:w-auto sm:ns-dialog max-w-full rounded-lg"
			onOpenAutoFocus={() => {
				// the dialog stays mounted, so pick up tag changes made since it was last open
				setTags(system?.tags ?? [])
			}}
			onCloseAutoFocus={() => {
				setHostValue(system?.host ?? "")
			}}
		>
			<Tabs value={tab} onValueChange={setTab}>
				<DialogHeader>
					<DialogTitle className="mb-1 pb-1 max-w-100 truncate pr-8">
						{system ? <Trans>Edit System</Trans> : <Trans>Add System</Trans>}
					</DialogTitle>
					<TabsList className="grid w-full grid-cols-2">
						<TabsTrigger value="docker">Docker</TabsTrigger>
						<TabsTrigger value="binary">
							<Trans>Binary</Trans>
						</TabsTrigger>
					</TabsList>
				</DialogHeader>
				{/* Keep both translations in the same grid cell so tab changes do not resize the dialog. */}
				<DialogDescription asChild className="mb-3 leading-relaxed">
					<div className="grid">
						{/* Docker (set tab index to prevent auto focusing content in edit system dialog) */}
						<TabsContent
							value="docker"
							forceMount
							tabIndex={-1}
							className="col-start-1 row-start-1 data-[state=inactive]:invisible"
						>
							<p className="w-0 min-w-full">
								<Trans>
									Copy the
									<code className="bg-muted px-1 rounded-sm leading-3">docker-compose.yml</code> content for the agent
									below, or register agents automatically with a{" "}
									<Link
										onClick={() => setOpen(false)}
										href={getPagePath($router, "settings", { name: "tokens" })}
										className="link"
									>
										universal token
									</Link>
									.
								</Trans>
							</p>
						</TabsContent>
						{/* Binary */}
						<TabsContent
							value="binary"
							forceMount
							tabIndex={-1}
							className="col-start-1 row-start-1 data-[state=inactive]:invisible"
						>
							<p className="w-0 min-w-full">
								<Trans>
									Copy the installation command for the agent below, or register agents automatically with a{" "}
									<Link
										onClick={() => setOpen(false)}
										href={getPagePath($router, "settings", { name: "tokens" })}
										className="link"
									>
										universal token
									</Link>
									.
								</Trans>
							</p>
						</TabsContent>
					</div>
				</DialogDescription>
				<form onSubmit={handleSubmit as any}>
					<div className="grid xs:grid-cols-[auto_1fr] gap-y-3 gap-x-4 items-center mt-1 mb-4">
						<Label htmlFor="name" className="xs:text-end">
							<Trans>Name</Trans>
						</Label>
						<Input id="name" name="name" defaultValue={system?.name} required />
						<Label htmlFor="host" className="xs:text-end">
							<Trans>Host / IP</Trans>
						</Label>
						<Input
							id="host"
							name="host"
							value={hostValue}
							required
							onChange={(e) => {
								setHostValue(e.target.value)
							}}
						/>
						<Label htmlFor="port" className={cn("xs:text-end", isUnixSocket && "hidden")}>
							<Trans>Port</Trans>
						</Label>
						<Input
							ref={port}
							name="port"
							id="port"
							defaultValue={system?.port || "45876"}
							required={!isUnixSocket}
							className={cn(isUnixSocket && "hidden")}
						/>
						<Label htmlFor="pkey" className="xs:text-end whitespace-pre">
							<Trans comment="Use 'Key' if your language requires many more characters">Public Key</Trans>
						</Label>
						<InputCopy value={publicKey} id="pkey" name="pkey" />
						<Label htmlFor="tkn" className="xs:text-end whitespace-pre">
							<Trans>Token</Trans>
						</Label>
						<InputCopy value={token} id="tkn" name="tkn" />
						<Label htmlFor="tags" className="xs:text-end self-start xs:pt-3">
							<Trans>Tags</Trans>
						</Label>
						<TagInput id="tags" name="newTag" value={tags} onChange={setTags} />
					</div>
					<DialogFooter className="flex justify-end gap-x-2 gap-y-3 flex-col mt-5">
						<div className="grid">
							{/* Docker */}
							<div className={cn("col-start-1 row-start-1", tab !== "docker" && "invisible")}>
								<CopyButton
									text={t({ message: "Copy docker compose", context: "Button to copy docker compose file content" })}
									onClick={async () =>
										copyDockerCompose(isUnixSocket ? hostValue : port.current?.value, publicKey, token)
									}
									icon={<DockerIcon className="size-4 -me-0.5" />}
									dropdownItems={[
										{
											text: t({ message: "Copy docker run", context: "Button to copy docker run command" }),
											onClick: async () =>
												copyDockerRun(isUnixSocket ? hostValue : port.current?.value, publicKey, token),
											icons: [DockerIcon],
										},
									]}
								/>
							</div>
							{/* Binary */}
							<div className={cn("col-start-1 row-start-1", tab !== "binary" && "invisible")}>
								<CopyButton
									text={t`Copy Linux command`}
									icon={<TuxIcon className="size-4" />}
									onClick={async () =>
										copyLinuxCommand(isUnixSocket ? hostValue : port.current?.value, publicKey, token)
									}
									dropdownItems={[
										{
											text: t({ message: "Homebrew command", context: "Button to copy install command" }),
											onClick: async () =>
												copyLinuxCommand(isUnixSocket ? hostValue : port.current?.value, publicKey, token, true),
											icons: [AppleIcon, TuxIcon],
										},
										{
											text: t({ message: "Windows command", context: "Button to copy install command" }),
											onClick: async () =>
												copyWindowsCommand(isUnixSocket ? hostValue : port.current?.value, publicKey, token),
											icons: [WindowsIcon],
										},
										{
											text: t({ message: "FreeBSD command", context: "Button to copy install command" }),
											onClick: async () =>
												copyLinuxCommand(isUnixSocket ? hostValue : port.current?.value, publicKey, token),
											icons: [FreeBsdIcon],
										},
										{
											text: t`Manual setup instructions`,
											url: "https://beszel.dev/guide/agent-installation#binary",
											icons: [ExternalLinkIcon],
										},
									]}
								/>
							</div>
						</div>
						{/* Save */}
						<Button>{system ? <Trans>Save System</Trans> : <Trans>Add System</Trans>}</Button>
					</DialogFooter>
				</form>
			</Tabs>
		</DialogContent>
	)
}

interface CopyButtonProps {
	text: string
	onClick: () => void
	dropdownItems: DropdownItem[]
	icon?: React.ReactElement<any>
}

const CopyButton = memo((props: CopyButtonProps) => {
	return (
		<div className="flex gap-0 rounded-lg">
			<Button
				type="button"
				variant="outline"
				onClick={props.onClick}
				className="rounded-e-none dark:border-e-0 grow flex items-center gap-2"
			>
				{props.text} {props.icon}
			</Button>
			<div className="w-px h-full bg-muted"></div>
			<DropdownMenu>
				<DropdownMenuTrigger asChild>
					<Button variant="outline" className={"px-2 rounded-s-none border-s-0"}>
						<ChevronDownIcon />
					</Button>
				</DropdownMenuTrigger>
				<InstallDropdown items={props.dropdownItems} />
			</DropdownMenu>
		</div>
	)
})
