// Package beszel provides core application constants and version information
// which are used throughout the application. The package keeps its upstream
// name so that Beszel commits apply without rewriting imports.
package beszel

import "github.com/blang/semver"

const (
	// Version is the version of infrarr-agent itself. It is reported in the
	// SSH identification and the system info, and self-update compares
	// releases against it.
	Version = "0.2.0"
	// ProtocolVersion is the Beszel version whose wire protocol this agent
	// speaks. It is used only for wire-format decisions, never for updates.
	ProtocolVersion = "0.21.2"
	// AppName is the name of the application, also its binary and service name.
	AppName = "infrarr-agent"
)

// MinVersionCbor is the minimum supported version for CBOR compatibility.
var MinVersionCbor = semver.MustParse("0.12.0")

// MinVersionAgentResponse is the minimum supported version for AgentResponse compatibility.
var MinVersionAgentResponse = semver.MustParse("0.13.0")

// MinVersionZfsData is the minimum agent version that supports ZFS detail requests.
var MinVersionZfsData = semver.MustParse("0.18.9")

// MinVersionNetworkMonitors is the minimum agent version that supports network monitor sync.
var MinVersionNetworkMonitors = semver.MustParse("0.20.0")
