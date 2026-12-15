import { useEffect, useMemo, useRef, useState } from "react"
import { plural } from "@lingui/core/macro"
import { Trans, useLingui } from "@lingui/react/macro"
import { useStore } from "@nanostores/react"
import { pb } from "@/lib/api"
import {
	Dialog,
	DialogContent,
	DialogDescription,
	DialogFooter,
	DialogHeader,
	DialogTitle,
} from "@/components/ui/dialog"
import { Button } from "@/components/ui/button"
import { Input } from "@/components/ui/input"
import { Label } from "@/components/ui/label"
import { Select, SelectContent, SelectItem, SelectTrigger, SelectValue } from "@/components/ui/select"
import { PlusIcon } from "lucide-react"
import { useToast } from "@/components/ui/use-toast"
import { SystemMultiSelect } from "@/components/network-monitors-table/monitor-dialog"
import { AUTOMATIC_SERVER, type SpeedtestServer, SpeedtestServerSelect } from "./speedtest-server-select"
import { $systems } from "@/lib/stores"
import { supportsSpeedtests } from "@/lib/utils"
import {
	getSpeedtestScheduleGaps,
	MIN_SPEEDTEST_GAP,
	normalizeSpeedtestSchedule,
	randomScheduleMinute,
} from "@/lib/speedtest-utils"
import type { SpeedtestRecord } from "@/types"
import type { ClientResponseError } from "pocketbase"

/** Hub error for a system that already has a speedtest for the chosen server and interface. */
const DUPLICATE_SPEEDTEST_ERROR = "This system already has a speedtest for this server and interface."

export function AddSpeedtestDialog({ systemId }: { systemId?: string }) {
	const [open, setOpen] = useState(false)
	const { t } = useLingui()
	const systems = useStore($systems)
	const hasEligibleSystems = systemId ? true : systems.some(supportsSpeedtests)

	return (
		<>
			<Button variant="outline" onClick={() => setOpen(true)} disabled={!hasEligibleSystems}>
				<PlusIcon className="size-4 me-1" />
				<span className="sm:hidden">
					<Trans>Add</Trans>
				</span>
				<span className="hidden sm:inline">
					<Trans>Add {{ foo: t`Speedtest` }}</Trans>
				</span>
			</Button>
			<Dialog open={open} onOpenChange={setOpen}>
				<SpeedtestDialogContent open={open} setOpen={setOpen} systemId={systemId} />
			</Dialog>
		</>
	)
}

export function EditSpeedtestDialog({
	open,
	setOpen,
	systemId,
	speedtest,
}: {
	open: boolean
	setOpen: (open: boolean) => void
	systemId?: string
	speedtest?: SpeedtestRecord
}) {
	const hasOpened = useRef(false)
	if (!speedtest && !hasOpened.current) {
		return null
	}
	hasOpened.current = true
	return (
		<Dialog open={open} onOpenChange={setOpen}>
			<SpeedtestDialogContent open={open} setOpen={setOpen} systemId={systemId} speedtest={speedtest} />
		</Dialog>
	)
}

function SpeedtestDialogContent({
	open,
	setOpen,
	systemId,
	speedtest,
}: {
	open: boolean
	setOpen: (open: boolean) => void
	systemId?: string
	speedtest?: SpeedtestRecord
}) {
	const [servers, setServers] = useState<SpeedtestServer[]>([AUTOMATIC_SERVER])
	const [iface, setIface] = useState("")
	const [schedule, setSchedule] = useState("")
	const [loading, setLoading] = useState(false)
	const [selectedSystemId, setSelectedSystemId] = useState("")
	const [selectedSystemIds, setSelectedSystemIds] = useState<Set<string>>(new Set())
	const systems = useStore($systems)
	const { toast } = useToast()
	const { t } = useLingui()
	const isEditing = !!speedtest
	// System, server and interface combinations created in this session, so a retry after a partial failure skips them.
	const createdPairs = useRef(new Set<string>())
	// Changing the system, server or interface replaces the speedtest, which deletes its history.
	const replacesSpeedtest =
		isEditing &&
		((!!selectedSystemId && selectedSystemId !== speedtest.system) ||
			servers[0]?.id !== speedtest.server_id ||
			iface.trim() !== (speedtest.interface ?? ""))

	// Initialize form fields with speedtest values (if editing) or defaults (if adding).
	useEffect(() => {
		if (!open) {
			return
		}
		setServers([
			speedtest?.server_id
				? { id: speedtest.server_id, name: speedtest.server_name, location: speedtest.server_location }
				: AUTOMATIC_SERVER,
		])
		createdPairs.current = new Set()
		setIface(speedtest?.interface ?? "")
		// New speedtests default to every 6 hours at a random minute, so systems don't all test at once.
		setSchedule(speedtest?.schedule ?? `${randomScheduleMinute()} */6 * * *`)
		setSelectedSystemId(speedtest?.system ?? "")
		setSelectedSystemIds(new Set())
		setLoading(false)
	}, [open, speedtest])

	const normalizedSchedule = normalizeSpeedtestSchedule(schedule)
	const scheduleError = useMemo(() => {
		if (!normalizedSchedule) return ""
		const gaps = getSpeedtestScheduleGaps(normalizedSchedule)
		if (!gaps) return t`Invalid cron expression, or it never runs.`
		if (gaps.min < MIN_SPEEDTEST_GAP) return t`Runs must be at least ${MIN_SPEEDTEST_GAP} minutes apart.`
		return ""
	}, [normalizedSchedule, t])

	async function handleSubmit(e: React.FormEvent) {
		e.preventDefault()
		setLoading(true)

		const targetSystems = systemId ? [systemId] : speedtest ? [selectedSystemId] : Array.from(selectedSystemIds)
		const remainingSystemIds = new Set(targetSystems)
		try {
			if (!targetSystems.length || !targetSystems[0]) throw new Error("Select at least one system.")
			if (!servers.length) throw new Error("Select at least one server.")
			const payload = (server: SpeedtestServer) => ({
				server_id: server.id,
				server_name: server.name,
				server_location: server.location,
				interface: iface.trim(),
				schedule: normalizeSpeedtestSchedule(schedule),
			})
			if (speedtest) {
				await pb.collection("speedtests").update(speedtest.id, { ...payload(servers[0]), system: targetSystems[0] })
			} else {
				let skipped = 0
				for (const system of targetSystems) {
					for (const server of servers) {
						const pair = `${system}:${server.id}:${iface.trim()}`
						if (createdPairs.current.has(pair)) continue
						try {
							await pb.collection("speedtests").create({ ...payload(server), system, enabled: true })
						} catch (err) {
							const { status, message } = err as ClientResponseError
							if (status !== 400 || message !== DUPLICATE_SPEEDTEST_ERROR) throw err
							skipped++
						}
						createdPairs.current.add(pair)
					}
					remainingSystemIds.delete(system)
				}
				if (skipped) {
					toast({
						title: plural(skipped, {
							one: "# speedtest already existed and was skipped",
							other: "# speedtests already existed and were skipped",
						}),
					})
				}
			}
			setOpen(false)
		} catch (err: unknown) {
			if (!speedtest && !systemId) {
				// Retain only unfinished systems so retrying cannot duplicate successful creates.
				setSelectedSystemIds(remainingSystemIds)
			}
			toast({ variant: "destructive", title: t`Error`, description: (err as Error)?.message })
		} finally {
			setLoading(false)
		}
	}

	return (
		<DialogContent className="max-w-md">
			<DialogHeader>
				<DialogTitle>
					{isEditing ? <Trans>Edit {{ foo: t`Speedtest` }}</Trans> : <Trans>Add {{ foo: t`Speedtest` }}</Trans>}
				</DialogTitle>
				<DialogDescription>
					<Trans>Run scheduled speedtests from this agent with the Ookla speedtest CLI.</Trans>
				</DialogDescription>
			</DialogHeader>
			<form onSubmit={handleSubmit} className="grid gap-4 tabular-nums">
				{!systemId && !isEditing && (
					<div className="grid gap-2">
						<Label htmlFor="speedtest-systems">
							<Trans>Systems</Trans>
						</Label>
						<SystemMultiSelect
							id="speedtest-systems"
							selectedSystemIds={selectedSystemIds}
							onChange={setSelectedSystemIds}
							disabled={loading}
							isEligible={supportsSpeedtests}
						/>
					</div>
				)}
				{!systemId && isEditing && (
					<div className="grid gap-2">
						<Label>
							<Trans>System</Trans>
						</Label>
						<Select value={selectedSystemId} onValueChange={setSelectedSystemId} required>
							<SelectTrigger>
								<SelectValue placeholder={t`Select a system`} />
							</SelectTrigger>
							<SelectContent>
								{systems
									.filter((sys) => sys.id === speedtest?.system || supportsSpeedtests(sys))
									.map((sys) => (
										<SelectItem key={sys.id} value={sys.id}>
											{sys.name}
										</SelectItem>
									))}
							</SelectContent>
						</Select>
					</div>
				)}
				<div className="grid gap-2">
					<Label htmlFor="speedtest-server">{isEditing ? <Trans>Server</Trans> : <Trans>Servers</Trans>}</Label>
					<SpeedtestServerSelect
						id="speedtest-server"
						value={servers}
						onChange={setServers}
						multiple={!isEditing}
						disabled={loading}
					/>
					{replacesSpeedtest && (
						<p className="text-xs text-red-500">
							<Trans>
								Changing the system, server or interface creates a new speedtest. Its past results will be deleted.
							</Trans>
						</p>
					)}
					{!isEditing && (
						<p className="text-xs text-muted-foreground">
							<Trans>
								A separate speedtest is added for each selected server on each system. Automatic picks the best server
								for each run.
							</Trans>
						</p>
					)}
				</div>
				<div className="grid gap-2">
					<Label htmlFor="speedtest-interface">
						<Trans>Interface</Trans>
					</Label>
					<Input
						id="speedtest-interface"
						value={iface}
						onChange={(e) => setIface(e.target.value)}
						placeholder={t`Default`}
						maxLength={100}
						disabled={loading}
					/>
					<p className="text-xs text-muted-foreground">
						<Trans>Network interface on the agent to run the test from. Leave empty to use the default route.</Trans>
					</p>
				</div>
				<div className="grid gap-2">
					<Label htmlFor="speedtest-schedule">
						<Trans>Schedule</Trans>
					</Label>
					<Input
						id="speedtest-schedule"
						className="font-mono"
						value={schedule}
						onChange={(e) => setSchedule(e.target.value)}
						placeholder="0 */6 * * *"
						maxLength={100}
						aria-invalid={!!scheduleError}
						disabled={loading}
						required
					/>
					{scheduleError ? (
						<p className="text-xs text-red-500">{scheduleError}</p>
					) : (
						<p className="text-xs text-muted-foreground">
							<Trans>
								Cron expression in the agent's local time. Runs must be at least {MIN_SPEEDTEST_GAP} minutes apart, and
								each run uses your full bandwidth for about 30 seconds.
							</Trans>
						</p>
					)}
					{!isEditing && !systemId && selectedSystemIds.size > 1 && (
						<p className="text-xs text-muted-foreground">
							<Trans>
								All selected systems run at the same times. Use different schedules for systems on the same network, or
								their results will be too low.
							</Trans>
						</p>
					)}
				</div>
				<DialogFooter>
					<Button
						type="submit"
						disabled={
							loading ||
							!servers.length ||
							!normalizedSchedule ||
							!!scheduleError ||
							(!systemId && (isEditing ? !selectedSystemId : !selectedSystemIds.size))
						}
					>
						{isEditing ? <Trans>Save {{ foo: t`Speedtest` }}</Trans> : <Trans>Add {{ foo: t`Speedtest` }}</Trans>}
					</Button>
				</DialogFooter>
			</form>
		</DialogContent>
	)
}
