import { t } from "@lingui/core/macro"
import { ContainerIcon, CpuIcon, FilesIcon, HardDriveIcon, MemoryStickIcon, NetworkIcon, PackageOpenIcon, RotateCcwIcon, ServerCrashIcon, ServerIcon, ShieldCheckIcon, UnplugIcon } from "lucide-react"
import { computed } from "nanostores"
import type { RecordSubscription } from "pocketbase"
import { EthernetIcon, GpuIcon } from "@/components/ui/icons"
import { $alerts } from "@/lib/stores"
import type { AlertInfo, AlertRecord } from "@/types"
import { pb } from "./api"
import { formatTemperature, toFixedFloat, updateFavicon } from "./utils"
import { ThermometerIcon, BatteryMediumIcon, HourglassIcon } from "@/components/ui/icons"

/** Threshold value and unit as shown to the user. Temperature thresholds are stored in Celsius and follow the temperature unit setting. */
export function formatAlertValue(name: string, value: number): { value: number; unit: string } {
  if (name === "Temperature") {
    const temp = formatTemperature(value)
    return { value: toFixedFloat(temp.value, 1), unit: temp.unit }
  }
  return { value, unit: alertInfo[name]?.unit ?? "" }
}

/** Alert info for each alert type */
export const alertInfo: Record<string, AlertInfo> = {
  Status: {
    name: () => t`Status`,
    unit: "",
    icon: ServerIcon,
    desc: () => t`Triggers when status switches between up and down`,
    /** "for x minutes" is appended to desc when only one value */
    singleDesc: () => `${t`System`} ${t`Down`}`,
  },
  CPU: {
    name: () => t`CPU Usage`,
    unit: "%",
    icon: CpuIcon,
    desc: () => t`Triggers when CPU usage exceeds a threshold`,
  },
  CPUIOWait: {
    name: () => t`CPU I/O Wait`,
    unit: "%",
    icon: CpuIcon,
    desc: () => t`Triggers when CPU I/O wait exceeds a threshold`,
  },
  CPUSteal: {
    name: () => t`CPU Steal Time`,
    unit: "%",
    icon: CpuIcon,
    desc: () => t`Triggers when CPU steal time exceeds a threshold`,
  },
  Memory: {
    name: () => t`Memory Usage`,
    unit: "%",
    icon: MemoryStickIcon,
    desc: () => t`Triggers when memory usage exceeds a threshold`,
  },
  Disk: {
    name: () => t`Disk Usage`,
    unit: "%",
    icon: HardDriveIcon,
    desc: () => t`Triggers when usage of any disk exceeds a threshold`,
  },
  Inodes: {
    name: () => t`Inode Usage`,
    unit: "%",
    icon: FilesIcon,
    desc: () => t`Triggers when inode usage of any filesystem exceeds a threshold`,
  },
  Bandwidth: {
    name: () => t`Bandwidth`,
    unit: " MB/s",
    icon: EthernetIcon,
    desc: () => t`Triggers when combined up/down exceeds a threshold`,
    max: 250,
    // 1024 to match the hub, which converts bandwidth with 1024 * 1024
    units: [
      { unit: " MB/s", factor: 1, min: 1, max: 250, step: 1, inputStep: 0.1 },
      { unit: " GB/s", factor: 1024, min: 0.1, max: 5, step: 0.1 },
    ],
  },
  NetworkMonitorLoss: {
    name: () => t`Network Monitor Loss`,
    unit: "%",
    icon: NetworkIcon,
    desc: () => t`Triggers when one hour loss exceeds a threshold`,
    // note: () => t`Uses available history after three probes.`,
    noDuration: true,
    min: 0,
    max: 99.9,
    step: 0.1,
    start: 5,
  },
  NetworkMonitorDown: {
    name: () => t`Network Monitor Down`,
    unit: "",
    icon: UnplugIcon,
    desc: () => t`Triggers when checks fail several times in a row`,
    noDuration: true,
    min: 1,
    max: 20,
    start: 3,
  },
  NetworkMonitorCert: {
    name: () => t`Certificate Expiration`,
    unit: " days",
    icon: ShieldCheckIcon,
    desc: () => t`Triggers when an HTTPS certificate nears expiration`,
    noDuration: true,
    min: 1,
    max: 365,
    start: 14,
  },
  GPU: {
    name: () => t`GPU Usage`,
    unit: "%",
    icon: GpuIcon,
    desc: () => t`Triggers when GPU usage exceeds a threshold`,
  },
  Temperature: {
    name: () => t`Temperature`,
    unit: "°C",
    icon: ThermometerIcon,
    desc: () => t`Triggers when any sensor exceeds a threshold`,
  },
  LoadAvg1: {
    name: () => t`Load Average 1m`,
    unit: "",
    icon: HourglassIcon,
    max: 1000, // high enough for servers with hundreds of threads (#2726)
    min: 0.1,
    start: 10,
    step: 0.1,
    desc: () => t`Triggers when 1 minute load average exceeds a threshold`,
  },
  LoadAvg5: {
    name: () => t`Load Average 5m`,
    unit: "",
    icon: HourglassIcon,
    max: 1000, // high enough for servers with hundreds of threads (#2726)
    min: 0.1,
    start: 10,
    step: 0.1,
    desc: () => t`Triggers when 5 minute load average exceeds a threshold`,
  },
  LoadAvg15: {
    name: () => t`Load Average 15m`,
    unit: "",
    icon: HourglassIcon,
    min: 0.1,
    max: 1000, // high enough for servers with hundreds of threads (#2726)
    start: 10,
    step: 0.1,
    desc: () => t`Triggers when 15 minute load average exceeds a threshold`,
  },
  Battery: {
    name: () => t`Battery`,
    unit: "%",
    icon: BatteryMediumIcon,
    desc: () => t`Triggers when battery charge drops below a threshold`,
    start: 20,
    invert: true,
  },
  ContainerHealth: {
    name: () => t`Container Health`,
    unit: "",
    icon: ContainerIcon,
    desc: () => t`Triggers when a container's health check reports unhealthy`,
    note: () =>
      t`Notifications may include recent container log excerpts.`,
    triggeredDesc: () => t`One or more containers are unhealthy`,
    singleDesc: () => `${t`Container`} ${t`Unhealthy`}`,

  },
  PackageUpdates: {
    name: () => t`Package Updates`,
    unit: "",
    icon: PackageOpenIcon,
    desc: () => t`Triggers when package updates are available`,
    // value: 0 normal and security, 1 security only, 2 normal only
    triggeredDesc: (value) =>
      value === 1
        ? t`Security updates are available`
        : value === 2
          ? t`Normal updates are available`
          : t`Package updates are available`,
    /** Fires when the agent reports updates - it only checks for them periodically */
    noDuration: true,
    noThreshold: true,
    valueOptions: {
      label: () => t`Type`,
      options: [
        { value: 0, label: () => t`Normal and security` },
        { value: 1, label: () => t`Security only` },
        { value: 2, label: () => t`Normal only` },
      ],
    },
    note: () => t`Only apt, dnf and zypper report security updates`,
  },
  SystemdFailed: {
    name: () => t`Failed Services`,
    unit: "",
    icon: ServerCrashIcon,
    desc: () => t`Triggers when any systemd service enters the failed state`,
    triggeredDesc: () => t`One or more services are in a failed state`,
    /** Fires on first observation - the agent only polls systemd every 10 minutes */
    noDuration: true,
    noThreshold: true,
  },
  Reboot: {
    name: () => t`Reboot`,
    unit: "",
    icon: RotateCcwIcon,
    desc: () => t`Triggers when the system restarts`,
    noDuration: true,
    noThreshold: true,
  },
} as const

/** Triggered alerts of a known type, shared by the active alerts banner and the favicon */
export const $activeAlerts = computed($alerts, (alerts) => {
  const activeAlerts: AlertRecord[] = []
  for (const systemAlerts of Object.values(alerts)) {
    for (const alert of systemAlerts.values()) {
      if (alert.triggered && alert.name in alertInfo) {
        activeAlerts.push(alert)
      }
    }
  }
  return activeAlerts
})

/** Helper to manage user alerts */
export const alertManager = (() => {
  const collection = pb.collection<AlertRecord>("alerts")
  let unsub: () => void

  /** Fields to fetch from alerts collection */
  const fields = "id,name,system,value,min,triggered"

  // show the number of active alerts on the favicon
  $activeAlerts.listen((activeAlerts) => updateFavicon(activeAlerts.length))

  /** Fetch alerts from collection */
  async function fetchAlerts(): Promise<AlertRecord[]> {
    return await collection.getFullList<AlertRecord>({ fields, sort: "updated" })
  }

  /** Format alerts into a map of system id to alert name to alert record */
  function add(alerts: AlertRecord[]) {
    for (const alert of alerts) {
      const systemId = alert.system
      const systemAlerts = $alerts.get()[systemId] ?? new Map()
      const newAlerts = new Map(systemAlerts)
      newAlerts.set(alert.name, alert)
      $alerts.setKey(systemId, newAlerts)
    }
  }

  function remove(alerts: Pick<AlertRecord, "name" | "system">[]) {
    for (const alert of alerts) {
      const systemId = alert.system
      const systemAlerts = $alerts.get()[systemId]
      const newAlerts = new Map(systemAlerts)
      newAlerts.delete(alert.name)
      $alerts.setKey(systemId, newAlerts)
    }
  }

  const actionFns = {
    create: add,
    update: add,
    delete: remove,
  }

  // batch alert updates to prevent unnecessary re-renders when adding many alerts at once
  const batchUpdate = (() => {
    const batch = new Map<string, RecordSubscription<AlertRecord>>()
    let timeout: ReturnType<typeof setTimeout>

    return (data: RecordSubscription<AlertRecord>) => {
      const { record } = data
      batch.set(`${record.system}${record.name}`, data)
      clearTimeout(timeout)
      timeout = setTimeout(() => {
        const groups = { create: [], update: [], delete: [] } as Record<string, AlertRecord[]>
        for (const { action, record } of batch.values()) {
          groups[action]?.push(record)
        }
        for (const key in groups) {
          if (groups[key].length) {
            actionFns[key as keyof typeof actionFns]?.(groups[key])
          }
        }
        batch.clear()
      }, 50)
    }
  })()

  async function subscribe() {
    unsub = await collection.subscribe("*", batchUpdate, { fields })
  }

  function unsubscribe() {
    unsub?.()
  }

  async function refresh() {
    const records = await fetchAlerts()
    add(records)
  }

  return {
    /** Add alerts to store */
    add,
    /** Remove alerts from store */
    remove,
    /** Subscribe to alerts */
    subscribe,
    /** Unsubscribe from alerts */
    unsubscribe,
    /** Refresh alerts with latest data from hub */
    refresh,
  }
})()
