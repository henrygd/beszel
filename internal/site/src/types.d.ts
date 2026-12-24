import type { RecordModel } from "pocketbase"
import type { Theme } from "@/components/theme-provider"
import type { Unit, Os, BatteryState, HourFormat, ConnectionType, ServiceStatus, ServiceSubState } from "@/lib/enums"
import type { TagColors } from "@/lib/tags"

// global window properties
declare global {
	var BESZEL: {
		BASE_PATH: string
		HUB_VERSION: string
		HUB_URL: string
		OAUTH_DISABLE_POPUP: boolean
		AUTO_LOGIN?: boolean
	}
}

export interface FingerprintRecord extends RecordModel {
	id: string
	system: string
	fingerprint: string
	token: string
	expand: {
		system: {
			name: string
		}
	}
}

export interface SystemRecord extends RecordModel {
	name: string
	host: string
	status: "up" | "down" | "paused" | "pending"
	port: string
	info: SystemInfo
	v: string
	updated: string
	/** null for systems saved before tags were added */
	tags?: string[] | null
}

export interface WiFi {
	s?: string
	r?: number
	/** access point; r is the average RSSI of associated clients */
	a?: boolean
	/** connection profile name (Windows), only sent when it differs from the SSID */
	p?: string
}

export interface SystemInfo {
	/** connected Wi-Fi interfaces */
	wf?: Record<string, WiFi>
	/** hostname */
	h: string
	/** kernel **/
	k?: string
	/** cpu percent */
	cpu: number
	/** cpu threads */
	t?: number
	/** cpu cores */
	c: number
	/** cpu model */
	m: string
	/** load average */
	la?: [number, number, number]
	/** operating system */
	o?: string
	/** uptime */
	u: number
	/** memory percent */
	mp: number
	/** swap percent, missing when the system has no swap configured */
	sp?: number
	/** disk percent */
	dp: number
	/** root filesystem inode used percent */
	ip?: number
	/** battery percent and state */
	bat?: [number, BatteryState]
	/** bandwidth (mb) */
	b: number
	/** bandwidth bytes */
	bb?: number
	/** bandwidth bytes sent */
	bs?: number
	/** bandwidth bytes received */
	br?: number
	/** agent version */
	v: string
	/** agent can read the system journal */
	jl?: boolean
	/** system is using podman */
	p?: boolean
	/** highest gpu utilization (present, even if 0, when the system has GPU data) */
	g?: number
	/** dashboard display temperature */
	dt?: number
	/** operating system */
	os?: Os
	/** connection type */
	ct?: ConnectionType
	/** extra filesystem percentages */
	efs?: Record<string, number>
	/** services [totalServices, numFailedServices] */
	sv?: [number, number]
	/** unix timestamp of last agent data delivery */
	ls?: number
	/** custom root disk name */
	rdn?: string
	/** pending package updates [total, security] (security omitted if unknown) */
	pu?: [number, number?, number?]
	/** proxmox guests [total, running], missing if the last poll failed (use pvc to check if configured) */
	pve?: [number, number]
	/** proxmox monitoring is configured on the agent */
	pvc?: boolean
	/** containers [running, withIssues] (issues: unhealthy running + crashed stopped) */
	cn?: [number, number]
}

export interface SystemStats {
	/** cpu percent */
	cpu: number
	/** peak cpu */
	cpum?: number
	/** cpu breakdown [user, system, iowait, steal, idle, irq, softirq, nice] (0-100 integers) */
	cpub?: number[]
	/** per-core cpu usage [CPU0..] (0-100 integers) */
	cpus?: number[]
	/** load average */
	la?: [number, number, number]
	/** memory bytes [total, used, buffer + cache, zfs arc] */
	mem?: [number, number, number, number]
	/** max used memory (bytes) */
	memm?: number
	/** swap bytes [total, used] */
	swap?: [number, number]
	/** @deprecated total memory (gb) - records before 0.21.1 */
	m?: number
	/** @deprecated memory used (gb) - records before 0.21.1 */
	mu?: number
	/** memory percent */
	mp: number
	/** @deprecated memory buffer + cache (gb) - records before 0.21.1 */
	mb?: number
	/** @deprecated max used memory (gb) - records before 0.21.1 */
	mm?: number
	/** @deprecated zfs arc memory (gb) - records before 0.21.1 */
	mz?: number
	/** @deprecated swap space (gb) - records before 0.21.1 */
	s?: number
	/** @deprecated swap used (gb) - records before 0.21.1 */
	su?: number
	/** swap I/O [in, out] (bytes/sec), missing if the agent doesn't report it */
	swio?: [number, number]
	/** disk size (gb) */
	d: number
	/** disk used (gb) */
	du: number
	/** disk percent */
	dp: number
	/** root filesystem inode total */
	it?: number
	/** root filesystem inode used */
	iu?: number
	/** disk I/O bytes [read, write] */
	dio?: [number, number]
	/** max disk I/O bytes [read, write] */
	diom?: [number, number]
	/** disk io stats [read time factor, write time factor, io utilization %, r_await ms, w_await ms, weighted io %] */
	dios?: [number, number, number, number, number, number]
	/** max disk io stats */
	diosm?: [number, number, number, number, number, number]
	/** cumulative device I/O bytes [total read, total write] */
	diot?: [number, number]
	/** network sent (mb) */
	ns: number
	/** network received (mb) */
	nr: number
	/** bandwidth bytes [sent, recv] */
	b?: [number, number]
	/** max network sent (mb) */
	nsm?: number
	/** max network received (mb) */
	nrm?: number
	/** max network sent (bytes) */
	bm?: [number, number]
	/** temperatures */
	t?: Record<string, number>
	/** fan speeds (RPM) — keyed by `<chip>_<label-or-fan-idx>` */
	f?: Record<string, number>
	/** extra filesystems */
	efs?: Record<string, ExtraFsStats>
	/** ZFS pool metrics */
	z?: Record<string, ZfsPool>
	/** GPU data */
	g?: Record<string, GPUData>
	/** battery percent and state */
	bat?: [number, BatteryState]
	/** battery percentages by device name */
	bats?: Record<string, number>
	/** Wi-Fi RSSI (dBm) by interface */
	wf?: Record<string, number>
	/** tcp socket counts [established (incl. close_wait), time_wait, total] (Linux only) */
	tcp?: [number, number, number]
	/** network interfaces [upload bytes, download bytes, total upload bytes, total download bytes] */
	ni?: Record<string, [number, number, number, number]>
	/** network interface event counts in the record's interval [errors sent, errors recv, discards sent, discards recv] */
	nie?: Record<string, [number, number, number, number]>
}

export interface GPUData {
	/** name */
	n: string
	/** memory used (mb) */
	mu?: number
	/** memory total (mb) */
	mt?: number
	/** usage (%) */
	u: number
	/** power (w) */
	p?: number
	/** power package (w) */
	pp?: number
	/** engines */
	e?: Record<string, number>
}

export interface ZfsPool {
	/** Friendly name; map keys are stable pool identities. */
	n?: string
	/** Equivalent filesystem charts are already displayed. */
	hu?: boolean
	hi?: boolean
	raw?: boolean
	/** total capacity (GiB) */
	d: number
	/** allocated (GiB) */
	du: number
	/** read throughput (bytes/s) */
	rb?: number
	/** write throughput (bytes/s) */
	wb?: number
	/** health: ONLINE, DEGRADED, FAULTED, ... */
	h?: string
}

export interface ZfsScrub {
	/** NONE, SCANNING, FINISHED, CANCELED */
	state?: string
	/** progress while scanning, e.g. "10.00%" */
	progress?: string
	errors?: number
}

export interface ZfsVdev {
	name: string
	state?: string
	readErrs?: number
	writeErrs?: number
	checksumErrs?: number
}

/** pending package update from GET /api/beszel/package-updates */
export interface PackageUpdate {
	name: string
	/** installed version, missing if unknown */
	current?: string
	available: string
	security?: boolean
	/** true if the package is held back by a phased update rollout */
	phased?: boolean
}

export interface PackageUpdates {
	/** package manager name, e.g. "apt" */
	manager?: string
	/** unix time in seconds of the last check */
	checkedAt?: number
	/** true if the package manager flags security updates per package */
	securityKnown?: boolean
	packages: PackageUpdate[] | null
}

export interface ZfsDataset {
	name: string
	used?: number
	avail?: number
	mount?: string
}

export interface ZfsPoolRecord extends RecordModel {
	display_name?: string
	raw?: boolean
	system: string
	name: string
	health: string
	/** zpool status: advisory message, when the pool carries one */
	status?: string
	size: number
	alloc: number
	free: number
	scrub: ZfsScrub | null
	vdevs: ZfsVdev[] | null
	datasets: ZfsDataset[] | null
	details_updated: string
	updated: string
}

export interface ExtraFsStats {
	/** disk size (gb) */
	d: number
	/** disk used (gb) */
	du: number
	/** inode total */
	it?: number
	/** inode used */
	iu?: number
	/** read per second (bytes) */
	rb: number
	/** write per second (bytes) */
	wb: number
	/** max read per second (bytes) */
	rbm: number
	/** max write per second (mb) */
	wbm: number
	/** disk io stats [read time factor, write time factor, io utilization %, r_await ms, w_await ms, weighted io %] */
	dios?: [number, number, number, number, number, number]
	/** max disk io stats */
	diosm?: [number, number, number, number, number, number]
	/** cumulative device read bytes */
	tr?: number
	/** cumulative device write bytes */
	tw?: number
}

export interface ContainerStatsRecord extends RecordModel {
	system: string
	stats: ContainerStats[]
	created: string | number
}

interface ContainerStats {
	/** name */
	n: string
	/** cpu percent */
	c: number
	/** memory used (mb) */
	m: number
	// network sent (mb)
	ns?: number
	// network received (mb)
	nr?: number
	/** bandwidth bytes [sent, recv] */
	b?: [number, number]
	/** disk bytes per second [read, write] */
	d?: [number, number]
}

/** Proxmox VE guest sample stored in pve_stats */
export interface PveGuestStats {
	/** vmid */
	i: number
	/** name */
	n: string
	/** cpu percent of host */
	c: number
	/** memory used (mb) */
	m: number
	/** network bytes per second [sent, recv] */
	b?: [number, number]
	/** disk bytes per second [read, write] */
	d?: [number, number]
}

export interface PveStatsRecord extends RecordModel {
	system: string
	stats: PveGuestStats[]
	created: string | number
}

/** Latest snapshot of a Proxmox VE guest (pve_guests) */
export interface PveGuestRecord extends RecordModel {
	id: string
	system: string
	vmid: number
	name: string
	type: "qemu" | "lxc"
	/** running, stopped, paused, suspended, unknown */
	status: string
	/** cpu percent of host */
	cpu: number
	/** vcpus */
	maxcpu: number
	/** memory bytes */
	mem: number
	maxmem: number
	/** disk bytes used (always 0 for qemu) */
	disk: number
	maxdisk: number
	/** bytes per second */
	netSent: number
	netRecv: number
	diskRead: number
	diskWrite: number
	/** seconds */
	uptime: number
	/** semicolon separated */
	tags: string
	hastate: string
	updated: number
}

export interface SystemStatsRecord extends RecordModel {
	system: string
	stats: SystemStats
	created: string | number
}

export interface AlertRecord extends RecordModel {
	id: string
	system: string
	name: string
	triggered: boolean
	value: number
	min: number
	// user: string
}

export interface AlertsHistoryRecord extends RecordModel {
	monitor_name?: string
	alert: string
	user: string
	system: string
	name: string
	val: number
	created: string
	resolved?: string | null
}

export interface QuietHoursRecord extends RecordModel {
	id: string
	user: string
	system: string
	type: "one-time" | "daily"
	start: string
	end: string
	expand?: {
		system?: {
			name: string
		}
	}
}

export interface ContainerRecord extends RecordModel {
	id: string
	system: string
	name: string
	image: string
	updatable?: boolean
	ports: string
	stack?: string
	cpu: number
	memory: number
	net: number
	diskIo?: boolean
	diskRead?: number
	diskWrite?: number
	health: number
	status: string
	updated: number
}

export type ChartTimes = "1m" | "1h" | "12h" | "24h" | "1w" | "30d"

export interface ChartTimeData {
	[key: string]: {
		type: "1m" | "10m" | "20m" | "120m" | "480m"
		expectedInterval: number
		label: () => string
		ticks?: number
		format: (timestamp: string) => string
		getOffset: (endTime: Date) => Date
		minVersion?: string
	}
}

export interface UserSettings {
	/** may be missing in settings stored by older versions -- use getUserChartTime() */
	chartTime?: ChartTimes
	/** last value picked for charts longer than 1h -- missing means "avg" */
	chartValue?: "avg" | "max"
	emails?: string[]
	webhooks?: string[]
	unitTemp?: Unit
	unitNet?: Unit
	unitDisk?: Unit
	colorWarn?: number
	colorCrit?: number
	hourFormat?: HourFormat
	layoutWidth?: number
	theme?: Theme
	cpuFixed?: boolean
	/** container chart colors: by usage in each chart (default), or the same color in every chart */
	containerColors?: "usage" | "consistent"
	/** swap chart: shown when swap was used in the chart range (default), or whenever swap is configured */
	swapChart?: "used" | "always"
	/** memory, swap, disk and inode usage charts: absolute values (default) or percent of the total */
	usageChartUnit?: "bytes" | "percent"
	lang?: string
	cols?: Record<string, boolean>
	statusFilter?: "all" | "up" | "down" | "paused" | "pending"
	viewMode?: "table" | "grid"
	sortMode?: Array<{ id: string; desc: boolean }>
	monitorCols?: Record<string, boolean>
	monitorSortMode?: Array<{ id: string; desc: boolean }>
	monitorSortModeSystem?: Array<{ id: string; desc: boolean }>
	containerCols?: Record<string, boolean>
	containerSortMode?: Array<{ id: string; desc: boolean }>
	containerSortModeSystem?: Array<{ id: string; desc: boolean }>
	/** whether the containers table is grouped by stack */
	containerGroupByStack?: boolean
	/** whether the all-systems network monitors table is grouped by name */
	monitorGroupByName?: boolean
	/** whether the systems table is grouped by tag */
	systemGroupByTag?: boolean
	/** colors picked for tags, by lowercased tag */
	tagColors?: TagColors
	systemdCols?: Record<string, boolean>
	systemdSortMode?: Array<{ id: string; desc: boolean }>
	smartCols?: Record<string, boolean>
	smartSortMode?: Array<{ id: string; desc: boolean }>
	smartSortModeSystem?: Array<{ id: string; desc: boolean }>
	/** whether the all-systems S.M.A.R.T. table is grouped by system */
	smartGroupBySystem?: boolean
	zfsCols?: Record<string, boolean>
	zfsSortMode?: Array<{ id: string; desc: boolean }>
	packageUpdateCols?: Record<string, boolean>
	packageUpdateSortMode?: Array<{ id: string; desc: boolean }>
	alertsHistoryCols?: Record<string, boolean>
	alertsHistorySortMode?: Array<{ id: string; desc: boolean }>
	pveCols?: Record<string, boolean>
	pveSortMode?: Array<{ id: string; desc: boolean }>
	pveSortModeSystem?: Array<{ id: string; desc: boolean }>
	grid?: boolean
	displayMode?: "default" | "tabs"
	/** Sync hover position across charts (#611) */
	chartSync?: ChartSync
}

export type ChartSync = "off" | "crosshair" | "tooltip"

type ChartDataContainer = {
	created: number | null
} & {
	[key: string]: key extends "created" ? never : ContainerStats
}

export interface SemVer {
	major: number
	minor: number
	patch: number
}

export interface ChartOptions {
	agentVersion: SemVer
	orientation: "right" | "left"
	chartTime: ChartTimes
}

export interface ChartData extends ChartOptions {
	systemStats: SystemStatsRecord[]
	containerData: ChartDataContainer[]
}

export interface AlertInfo {
	name: () => string
	unit: string
	icon: any
	desc: () => string
	max?: number
	min?: number
	step?: number
	start?: number
	/** Single value description (when there's only one value, like status) */
	singleDesc?: () => string
	/** Hides the duration slider for alerts that fire on first observation */
	noDuration?: boolean
	/** Hides the threshold control for binary alerts */
	noThreshold?: boolean
	/** Description shown instead of numeric threshold and duration values. Receives the alert's value. */
	triggeredDesc?: (value: number) => string
	/** Choices stored in the alert's value, shown instead of a threshold */
	valueOptions?: { label: () => string; options: { value: number; label: () => string }[] }
	/** Additional information that remains visible while the alert is enabled */
	note?: () => string
	invert?: boolean
	/** Selectable threshold units. Values are stored in the first unit (factor 1) */
	units?: AlertUnit[]
}

export interface AlertUnit {
	/** Unit suffix shown after the value */
	unit: string
	/** Multiplier converting a value in this unit to the stored value */
	factor: number
	min: number
	max: number
	step: number
	/** Finer step for the number input, which also accepts values down to this step */
	inputStep?: number
}

export type AlertMap = Record<string, Map<string, AlertRecord>>

export interface SmartData {
	/** model family */
	// mf?: string
	/** model name */
	mn?: string
	/** serial number */
	sn?: string
	/** firmware version */
	fv?: string
	/** capacity */
	c?: number
	/** smart status */
	s?: string
	/** disk name (like /dev/sda) */
	dn?: string
	/** disk type */
	dt?: string
	/** temperature */
	t?: number
	/** attributes */
	a?: SmartAttribute[]
}

export interface SmartAttribute {
	/** id */
	id?: number
	/** name */
	n: string
	/** value */
	v: number
	/** worst */
	w?: number
	/** threshold */
	t?: number
	/** raw value */
	rv?: number
	/** raw string */
	rs?: string
	/** when failed */
	wf?: string
}

export interface SystemDetailsRecord extends RecordModel {
	system: string
	hostname: string
	kernel: string
	cores: number
	threads: number
	/** physical CPU packages, 0 if unknown */
	sockets?: number
	cpu: string
	os: Os
	os_name: string
	memory: number
	podman: boolean
}

export interface SmartTrendMetric {
	raw: number
	delta_24h?: number
	delta_7d?: number
	delta_30d?: number
	delta_90d?: number
	delta_365d?: number
	previous_delta_7d?: number
	previous_delta_30d?: number
	consecutive_increasing: number
	consecutive_nonzero: number
	persisted_hours?: number
	remained_zero_hours?: number
}

export interface SmartHealthAnalysis {
	status: string
	reported_status: string
	warning_reasons?: string[]
	critical_reasons?: string[]
	metrics?: Record<string, SmartTrendMetric>
	accelerating_for_3_windows?: boolean
	pending_cleared_then_returned?: boolean
}

export interface SmartDeviceRecord extends RecordModel {
	id: string
	system: string
	name: string
	model: string
	state: string
	capacity: number
	temp: number
	firmware: string
	serial: string
	type: string
	hours: number
	cycles: number
	attributes: SmartAttribute[]
	smart_health?: SmartHealthAnalysis
	updated: string
}

export interface SystemdRecord extends RecordModel {
	system: string
	name: string
	state: ServiceStatus
	sub: ServiceSubState
	cpu: number
	cpuPeak: number
	memory: number
	memPeak: number
	updated: number
}

export interface SystemdServiceDetails {
	AccessSELinuxContext: string
	ActivationDetails: any[]
	ActiveEnterTimestamp: number
	ActiveEnterTimestampMonotonic: number
	ActiveExitTimestamp: number
	ActiveExitTimestampMonotonic: number
	ActiveState: string
	After: string[]
	AllowIsolate: boolean
	AssertResult: boolean
	AssertTimestamp: number
	AssertTimestampMonotonic: number
	Asserts: any[]
	Before: string[]
	BindsTo: any[]
	BoundBy: any[]
	CPUUsageNSec: number
	CanClean: any[]
	CanFreeze: boolean
	CanIsolate: boolean
	CanLiveMount: boolean
	CanReload: boolean
	CanStart: boolean
	CanStop: boolean
	CollectMode: string
	ConditionResult: boolean
	ConditionTimestamp: number
	ConditionTimestampMonotonic: number
	Conditions: any[]
	ConflictedBy: any[]
	Conflicts: string[]
	ConsistsOf: any[]
	DebugInvocation: boolean
	DefaultDependencies: boolean
	Description: string
	Documentation: string[]
	DropInPaths: any[]
	ExecMainPID: number
	FailureAction: string
	FailureActionExitStatus: number
	Following: string
	FragmentPath: string
	FreezerState: string
	Id: string
	IgnoreOnIsolate: boolean
	InactiveEnterTimestamp: number
	InactiveEnterTimestampMonotonic: number
	InactiveExitTimestamp: number
	InactiveExitTimestampMonotonic: number
	InvocationID: string
	Job: Array<number | string>
	/** Duration of the last run of the service a timer starts */
	JobDurationUSec?: number
	/** Exit status of the last run of the service a timer starts */
	JobExitStatus?: number
	/** systemd result of the last run of the service a timer starts, or "running" */
	JobResult?: string
	JobRunningTimeoutUSec: number
	JobTimeoutAction: string
	JobTimeoutRebootArgument: string
	JobTimeoutUSec: number
	JoinsNamespaceOf: any[]
	/** Last run of a timer in unix microseconds */
	LastTriggerUSec?: number
	LoadError: string[]
	LoadState: string
	MainPID: number
	Markers: any[]
	MemoryCurrent: number
	MemoryLimit: number
	MemoryPeak: number
	NRestarts: number
	Names: string[]
	NeedDaemonReload: boolean
	/** Next run of a timer in unix microseconds */
	NextElapseUSec?: number
	OnFailure: any[]
	OnFailureJobMode: string
	OnFailureOf: any[]
	OnSuccess: any[]
	OnSuccessJobMode: string
	OnSuccessOf: any[]
	PartOf: any[]
	Perpetual: boolean
	PropagatesReloadTo: any[]
	PropagatesStopTo: any[]
	RebootArgument: string
	Refs: any[]
	RefuseManualStart: boolean
	RefuseManualStop: boolean
	ReloadPropagatedFrom: any[]
	RequiredBy: any[]
	Requires: string[]
	RequiresMountsFor: any[]
	Requisite: any[]
	RequisiteOf: any[]
	Result: string
	SliceOf: any[]
	SourcePath: string
	StartLimitAction: string
	StartLimitBurst: number
	StartLimitIntervalUSec: number
	StateChangeTimestamp: number
	StateChangeTimestampMonotonic: number
	StopPropagatedFrom: any[]
	StopWhenUnneeded: boolean
	SubState: string
	SuccessAction: string
	SuccessActionExitStatus: number
	SurviveFinalKillSignal: boolean
	TasksCurrent: number
	TasksMax: number
	/** Triggers of a timer. Not reported for services or by older agents. */
	TimerSchedule?: string[]
	Transient: boolean
	TriggeredBy: string[]
	Triggers: any[]
	UnitFilePreset: string
	UnitFileState: string
	UpheldBy: any[]
	Upholds: any[]
	WantedBy: any[]
	Wants: string[]
	WantsMountsFor: any[]
}

export interface BeszelInfo {
	key: string // public key
	v: string // version
	cu: boolean // check updates
}

export interface UpdateInfo {
	v: string // new version
	url: string // url to new version
}

export interface NetworkMonitorRecord {
	id: string
	system: string
	/** Optional display name; the target is shown when empty. */
	name: string
	target: string
	protocol: "icmp" | "tcp" | "http" | "dns"
	port: number
	server: string
	/** Skip TLS certificate verification for HTTPS targets. */
	skipTlsVerify: boolean
	/** Address family the agent probes over: 0 (auto), 4 (IPv4), or 6 (IPv6). */
	ipVersion: 0 | 4 | 6
	/** Accepted HTTP status codes and ranges, such as "200-299,401". Empty means any status below 400. */
	statusCodes: string
	res: number
	resMin1h: number
	resMax1h: number
	resAvg1h: number
	loss: number
	loss1h: number
	interval: number
	enabled: boolean
	/** Latest TLS certificate details, reported for HTTPS targets. */
	certInfo?: MonitorCertInfo | null
	updated: string
}

/** Leaf TLS certificate details reported by the agent. Timestamps are Unix milliseconds. */
export interface MonitorCertInfo {
	expires: number
	issuer?: string
}

/** Response times in microseconds and packet loss percentage (0-100). */
export interface MonitorStats {
	/** null when no probe succeeded, so there is no response time */
	res_avg: number | null
	res_min: number | null
	res_max: number | null
	loss: number
}

/** Raw per-monitor record stored in the DB. */
export interface RawMonitorStatsRecord {
	res_min: number
	res_max: number
	total_count: number
	success_count: number
	res_sum: number
	id?: string
	type?: string
	monitor: string
	created: number // unix timestamp (ms)
}

/**
 * Merged stats record keyed by monitor ID, used by chart components.
 * Constructed from multiple RawMonitorStatsRecord entries sharing the same timestamp.
 */
export interface NetworkMonitorStatsRecord {
	id?: string
	type?: string
	stats: Record<string, MonitorStats>
	created: number // unix timestamp (ms) for Recharts xAxis
}
