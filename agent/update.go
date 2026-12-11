package agent

import (
	"fmt"
	"os"
	"os/exec"
	"strings"

	"github.com/henrygd/beszel"
	"github.com/henrygd/beszel/internal/ghupdate"
)

// UpdateOwner and UpdateRepo name the GitHub repository the binary was built
// from; `update` installs releases of that repository only. They are set at
// build time, for example:
//
//	-ldflags "-X github.com/henrygd/beszel/agent.UpdateOwner=<owner> -X github.com/henrygd/beszel/agent.UpdateRepo=<repo>"
//
// A binary built without them refuses to update itself.
var (
	UpdateOwner string
	UpdateRepo  string
)

// serviceName is the name of the installed service and of its system user.
const serviceName = beszel.AppName

// restarter knows how to restart the agent service.
type restarter interface {
	Restart() error
}

type systemdRestarter struct{ cmd string }

func (s *systemdRestarter) Restart() error {
	unit := serviceName + ".service"
	// Only restart if the service is active
	if err := exec.Command(s.cmd, "is-active", unit).Run(); err != nil {
		return nil
	}
	ghupdate.ColorPrint(ghupdate.ColorYellow, "Restarting "+unit+" via systemd…")
	return exec.Command(s.cmd, "restart", unit).Run()
}

type openRCRestarter struct{ cmd string }

func (o *openRCRestarter) Restart() error {
	if err := exec.Command(o.cmd, serviceName, "status").Run(); err != nil {
		return nil
	}
	ghupdate.ColorPrint(ghupdate.ColorYellow, "Restarting "+serviceName+" via OpenRC…")
	return exec.Command(o.cmd, serviceName, "restart").Run()
}

func detectRestarter() restarter {
	if path, err := exec.LookPath("systemctl"); err == nil {
		return &systemdRestarter{cmd: path}
	}
	if path, err := exec.LookPath("rc-service"); err == nil {
		return &openRCRestarter{cmd: path}
	}
	return nil
}

// updateOptions holds everything selfUpdate needs, so tests can point it at a
// local server and a temporary executable.
type updateOptions struct {
	owner, repo     string
	apiBaseURL      string // empty: GitHub API
	downloadBaseURL string // empty: github.com
	httpClient      ghupdate.HttpClient
	executablePath  string // empty: the running executable
}

// errNoBuildRepository names the build settings that are missing.
func errNoBuildRepository(owner, repo string) error {
	var missing []string
	if owner == "" {
		missing = append(missing, "UpdateOwner")
	}
	if repo == "" {
		missing = append(missing, "UpdateRepo")
	}
	return fmt.Errorf("self-update is unavailable: this binary was built without %s; "+
		"build with -ldflags \"-X github.com/henrygd/beszel/agent.UpdateOwner=<owner> -X github.com/henrygd/beszel/agent.UpdateRepo=<repo>\"",
		strings.Join(missing, " and "))
}

// selfUpdate replaces the executable with the latest release of the build
// repository when that release is newer than the agent's own version.
func selfUpdate(opts updateOptions) (bool, error) {
	if opts.owner == "" || opts.repo == "" {
		return false, errNoBuildRepository(opts.owner, opts.repo)
	}
	return ghupdate.Update(ghupdate.Config{
		Owner:             opts.owner,
		Repo:              opts.repo,
		ArchiveExecutable: beszel.AppName,
		CurrentVersion:    beszel.Version,
		HttpClient:        opts.httpClient,
		ExecutablePath:    opts.executablePath,
		APIBaseURL:        opts.apiBaseURL,
		DownloadBaseURL:   opts.downloadBaseURL,
	})
}

// Update checks the build repository for a newer release of the agent,
// applies it, fixes SELinux context if needed, and restarts the service.
func Update() error {
	// Builds without self-update (container images, package managers) say so
	// first, whatever their build repository.
	if ghupdate.SelfUpdateDisabled {
		return ghupdate.ErrSelfUpdateDisabled
	}
	if UpdateOwner == "" || UpdateRepo == "" {
		return errNoBuildRepository(UpdateOwner, UpdateRepo)
	}

	exePath, err := os.Executable()
	if err != nil {
		return err
	}

	// ghupdate refuses an executable others could replace, then unpacks the
	// release in a private directory next to it, never in the data directory,
	// which the service user can write to while `update` runs as root.
	updated, err := selfUpdate(updateOptions{
		owner:          UpdateOwner,
		repo:           UpdateRepo,
		executablePath: exePath,
	})
	if err != nil {
		return err
	}
	if !updated {
		return nil
	}

	// make sure the file is executable
	if err := os.Chmod(exePath, 0755); err != nil {
		ghupdate.ColorPrintf(ghupdate.ColorYellow, "Warning: failed to set executable permissions: %v", err)
	}
	// The binary keeps the owner of the process that replaced it (root when run
	// by the update job): it must never be writable by the service user, since
	// root runs it.

	// Fix SELinux context if necessary
	if err := ghupdate.HandleSELinuxContext(exePath); err != nil {
		ghupdate.ColorPrintf(ghupdate.ColorYellow, "Warning: SELinux context handling: %v", err)
	}

	// Restart service if running under a recognised init system
	if r := detectRestarter(); r != nil {
		if err := r.Restart(); err != nil {
			ghupdate.ColorPrintf(ghupdate.ColorYellow, "Warning: failed to restart service: %v", err)
			ghupdate.ColorPrint(ghupdate.ColorYellow, "Please restart the service manually.")
		} else {
			ghupdate.ColorPrint(ghupdate.ColorGreen, "Service restarted successfully")
		}
	} else {
		ghupdate.ColorPrint(ghupdate.ColorYellow, "No supported init system detected; please restart manually if needed.")
	}

	return nil
}
