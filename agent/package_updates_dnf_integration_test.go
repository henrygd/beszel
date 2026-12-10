//go:build linux

package agent

import (
	"context"
	"errors"
	"os"
	"os/exec"
	"testing"

	"github.com/stretchr/testify/require"
)

// TestDnfIntegrationSkipsUnreadableRepo runs the agent check against the
// system dnf. It is skipped unless BESZEL_DNF_INTEGRATION=1. The machine must
// already be set up so that a plain `dnf -C check-update` fails because a repo
// cannot be read, which is the CloudLinux case in #2928.
func TestDnfIntegrationSkipsUnreadableRepo(t *testing.T) {
	if os.Getenv("BESZEL_DNF_INTEGRATION") != "1" {
		t.Skip("set BESZEL_DNF_INTEGRATION=1 to run against the system dnf")
	}
	if _, err := exec.LookPath("dnf"); err != nil {
		t.Fatal("dnf is not installed")
	}

	probe := exec.Command("dnf", "-q", "-C", "check-update")
	probe.Env = append(os.Environ(), "LC_ALL=C")
	err := probe.Run()
	var exitErr *exec.ExitError
	if err == nil || (errors.As(err, &exitErr) && exitErr.ExitCode() == 100) {
		t.Fatal("plain dnf check-update did not fail; this fixture does not hide a repo")
	}

	result, err := newDnfCheck(t.TempDir())(context.Background())
	require.NoError(t, err)
	t.Logf("counts=%v packages=%d", result.counts, len(result.packages))
}
