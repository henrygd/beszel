package common

import (
	"github.com/fxamacker/cbor/v2"
	"github.com/henrygd/beszel/internal/entities/smart"
	"github.com/henrygd/beszel/internal/entities/system"
	"github.com/henrygd/beszel/internal/entities/systemd"
)

type WebSocketAction = uint8

const (
	// Request system data from agent
	GetData WebSocketAction = iota
	// Check the fingerprint of the agent
	CheckFingerprint
	// Request container logs from agent
	GetContainerLogs
	// Request container info from agent
	GetContainerInfo
	// Request SMART data from agent
	GetSmartData
	// Request detailed systemd service info from agent
	GetSystemdInfo
	// Request ZFS detail data from agent
	GetZfsData
	// Sync network monitor configuration to agent
	SyncNetworkMonitors
	// Request the list of pending package updates from agent
	GetPackageUpdates
	// Request recent logs for a systemd service from the agent.
	GetSystemdLogs
	// Upstream actions are added above this line, in upstream order.
)

// Requests of this agent's own are numbered from 100 upward, as explicit
// constants, so upstream additions can never collide with them.
const (
	// Request the agent's name, versions and available features.
	GetCapabilities WebSocketAction = 100
	// Request the machine's cron jobs (read-only, no request data).
	GetCronJobs WebSocketAction = 101
	// Request the machine's systemd timers (read-only, no request data).
	GetTimers WebSocketAction = 102
)

// HubRequest defines the structure for requests sent from hub to agent.
type HubRequest[T any] struct {
	Action WebSocketAction `cbor:"0,keyasint"`
	Data   T               `cbor:"1,keyasint,omitempty,omitzero"`
	Id     *uint32         `cbor:"2,keyasint,omitempty"`
}

// AgentResponse defines the structure for responses sent from agent to hub.
type AgentResponse struct {
	Id          *uint32                    `cbor:"0,keyasint,omitempty"`
	SystemData  *system.CombinedData       `cbor:"1,keyasint,omitempty,omitzero"` // Legacy (<= 0.17)
	Fingerprint *FingerprintResponse       `cbor:"2,keyasint,omitempty,omitzero"` // Legacy (<= 0.17)
	Error       string                     `cbor:"3,keyasint,omitempty,omitzero"`
	String      *string                    `cbor:"4,keyasint,omitempty,omitzero"` // Legacy (<= 0.17)
	SmartData   map[string]smart.SmartData `cbor:"5,keyasint,omitzero"`           // Legacy (<= 0.17)
	ServiceInfo systemd.ServiceDetails     `cbor:"6,keyasint,omitempty,omitzero"` // Legacy (<= 0.17)
	// Data is the generic response payload for new endpoints (0.18+)
	Data          cbor.RawMessage `cbor:"7,keyasint,omitempty,omitzero"`
	SmartComplete bool            `cbor:"8,keyasint,omitempty,omitzero"`
}

// Capabilities is the answer to GetCapabilities. It tells the caller which
// agent it talks to and which optional features this process can report.
type Capabilities struct {
	Agent    string   `cbor:"0,keyasint"` // agent name
	Version  string   `cbor:"1,keyasint"` // agent version
	Protocol string   `cbor:"2,keyasint"` // Beszel version whose wire protocol the agent speaks
	Features []string `cbor:"3,keyasint"` // available features among containers, gpu, smart, systemd, cron, timers
	// Unavailable maps each feature that is not available to a short reason.
	Unavailable map[string]string `cbor:"4,keyasint"`
}

// CronAnswer is the answer to GetCronJobs.
type CronAnswer struct {
	Entries []CronEntry `cbor:"0,keyasint"`
	// Unreadable lists sources that exist but could not be read.
	Unreadable []string `cbor:"1,keyasint"`
	// Truncated is set when a cap cut entries, fields, files or sources.
	Truncated bool `cbor:"2,keyasint"`
}

// CronEntry is one job, disabled job or environment line of a crontab.
type CronEntry struct {
	Source   string `cbor:"0,keyasint"` // file path as seen by the host, without HOST_ROOT
	User     string `cbor:"1,keyasint"`
	Schedule string `cbor:"2,keyasint"` // five fields or @keyword; empty for env lines
	Command  string `cbor:"3,keyasint"` // command, or NAME=value for env lines
	Line     int    `cbor:"4,keyasint"` // 1-based line number in the source
	Disabled bool   `cbor:"5,keyasint"` // job commented out with #
	Env      bool   `cbor:"6,keyasint"` // environment line
}

// TimersAnswer is the answer to GetTimers.
type TimersAnswer struct {
	Timers []Timer `cbor:"0,keyasint"` // sorted by name
	// Truncated is set when a cap cut timers or fields.
	Truncated bool `cbor:"1,keyasint"`
}

// Timer is one systemd timer unit.
type Timer struct {
	Name        string `cbor:"0,keyasint"` // timer unit name, e.g. backup.timer
	Activates   string `cbor:"1,keyasint"` // unit the timer starts
	Next        int64  `cbor:"2,keyasint"` // next elapse, Unix ms; 0 = none
	Last        int64  `cbor:"3,keyasint"` // last trigger, Unix ms; 0 = never
	Result      string `cbor:"4,keyasint"` // systemd Result of the activated service; empty for other units
	State       string `cbor:"5,keyasint"` // active state of the timer unit
	Description string `cbor:"6,keyasint"`
}

type FingerprintRequest struct {
	Signature   []byte `cbor:"0,keyasint"`
	NeedSysInfo bool   `cbor:"1,keyasint"` // For universal token system creation
}

type FingerprintResponse struct {
	Fingerprint string `cbor:"0,keyasint"`
	// Optional system info for universal token system creation
	Hostname string `cbor:"1,keyasint,omitzero"`
	Port     string `cbor:"2,keyasint,omitzero"`
	Name     string `cbor:"3,keyasint,omitzero"`
}

type DataRequestOptions struct {
	CacheTimeMs    uint16 `cbor:"0,keyasint"`
	IncludeDetails bool   `cbor:"1,keyasint"`
}

type ZfsDataRequest struct {
	Force bool `cbor:"0,keyasint,omitempty"`
}

type ContainerLogsRequest struct {
	ContainerID string `cbor:"0,keyasint"`
}

type ContainerInfoRequest struct {
	ContainerID string `cbor:"0,keyasint"`
}

type SystemdInfoRequest struct {
	ServiceName string `cbor:"0,keyasint"`
}

type SystemdLogsRequest struct {
	ServiceName string `cbor:"0,keyasint"`
}
