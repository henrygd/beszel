package agent

import (
	"github.com/henrygd/beszel"
	"github.com/henrygd/beszel/agent/utils"
	"github.com/henrygd/beszel/internal/common"
)

// Feature names reported by GetCapabilities.
const (
	featureContainers = "containers"
	featureGPU        = "gpu"
	featureSmart      = "smart"
	featureSystemd    = "systemd"
	featureCron       = "cron"
	featureTimers     = "timers"
)

// Reasons reported for a feature that is not available.
const (
	reasonDisabled   = "disabled by setting"
	reasonNoDocker   = "no docker socket"
	reasonNoGPU      = "no gpu"
	reasonNoSmartctl = "smartctl not found"
	reasonNoSystemd  = "no systemd bus"
	reasonNoCrontab  = "no readable crontab"
)

// GetCapabilitiesHandler answers the agent's name, versions and the optional
// features this process can report.
type GetCapabilitiesHandler struct{}

func (h *GetCapabilitiesHandler) Handle(hctx *HandlerContext) error {
	return hctx.SendResponse(hctx.Agent.capabilities(), hctx.RequestID)
}

// capabilities reads the state the managers already hold; it runs no
// command and opens no connection. For cron it opens the sources until one
// is readable, without reading their content. Settings are read the way the
// managers read them, to tell a feature turned off from one that is missing.
func (a *Agent) capabilities() common.Capabilities {
	caps := common.Capabilities{
		Agent:       beszel.AppName,
		Version:     beszel.Version,
		Protocol:    beszel.ProtocolVersion,
		Features:    []string{},
		Unavailable: map[string]string{},
	}
	report := func(feature string, available bool, reason string) {
		if available {
			caps.Features = append(caps.Features, feature)
		} else {
			caps.Unavailable[feature] = reason
		}
	}

	// newDockerManager returns nil only when DOCKER_HOST is set to empty.
	dockerReason := reasonNoDocker
	if dockerHost, set := utils.GetEnv("DOCKER_HOST"); set && dockerHost == "" {
		dockerReason = reasonDisabled
	}
	// containers reflects the last container poll (or the start-up probe), not a live check.
	report(featureContainers, a.dockerManager != nil && a.dockerManager.reachable.Load(), dockerReason)

	gpuReason := reasonNoGPU
	if settingTrue("SKIP_GPU") {
		gpuReason = reasonDisabled
	}
	report(featureGPU, a.gpuManager != nil, gpuReason)

	// A SMART manager may exist without smartctl, for eMMC or mdraid health.
	report(featureSmart, a.smartManager != nil && a.smartManager.smartctlPath != "", reasonNoSmartctl)

	systemdReason := reasonNoSystemd
	if settingTrue("SKIP_SYSTEMD") {
		systemdReason = reasonDisabled
	}
	report(featureSystemd, a.systemdManager.active(), systemdReason)

	// cron opens the sources (reads no content) to tell whether one is readable.
	if settingTrue("SKIP_CRON") {
		report(featureCron, false, reasonDisabled)
	} else {
		report(featureCron, cronAvailable(cronHostRoot()), reasonNoCrontab)
	}

	// timers opens its own connection per request, to the systemd the
	// manager reached; SKIP_SYSTEMD=true turns it off as the handler does.
	report(featureTimers, a.systemdManager.active() && !settingTrue("SKIP_SYSTEMD"), systemdReason)

	return caps
}

// settingTrue reports whether a setting is "true", the value the managers
// test for their SKIP_ settings.
func settingTrue(name string) bool {
	value, _ := utils.GetEnv(name)
	return value == "true"
}
