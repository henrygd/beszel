//go:build unix

package ghupdate

import (
	"os"
	"path/filepath"
	"strings"
	"testing"
)

// exeIn creates an executable file in a new directory with the given modes.
func exeIn(t *testing.T, dirMode, fileMode os.FileMode) string {
	t.Helper()
	dir := filepath.Join(t.TempDir(), "bin")
	if err := os.Mkdir(dir, 0o700); err != nil {
		t.Fatal(err)
	}
	exe := filepath.Join(dir, "infrarr-agent")
	if err := os.WriteFile(exe, []byte("binary"), 0o700); err != nil {
		t.Fatal(err)
	}
	// Chmod after creation so the umask does not interfere.
	if err := os.Chmod(exe, fileMode); err != nil {
		t.Fatal(err)
	}
	if err := os.Chmod(dir, dirMode); err != nil {
		t.Fatal(err)
	}
	return exe
}

func expectRefused(t *testing.T, exe, reason string) {
	t.Helper()
	_, err := checkExecutableLocation(exe)
	if err == nil {
		t.Fatalf("expected %s to be refused", exe)
	}
	for _, want := range []string{"refusing to update", reason, "install script"} {
		if !strings.Contains(err.Error(), want) {
			t.Errorf("error %q does not mention %q", err, want)
		}
	}
}

func TestCheckExecutableLocation(t *testing.T) {
	t.Run("owner-only directory and file are accepted", func(t *testing.T) {
		exe := exeIn(t, 0o755, 0o755)
		got, err := checkExecutableLocation(exe)
		if err != nil {
			t.Fatal(err)
		}
		if got != exe {
			t.Errorf("resolved %q, want %q", got, exe)
		}
	})

	t.Run("group-writable directory is refused", func(t *testing.T) {
		expectRefused(t, exeIn(t, 0o775, 0o755), "writable by group or others")
	})

	t.Run("world-writable directory is refused", func(t *testing.T) {
		expectRefused(t, exeIn(t, 0o757, 0o755), "writable by group or others")
	})

	t.Run("sticky world-writable directory is refused", func(t *testing.T) {
		expectRefused(t, exeIn(t, 0o1777, 0o755), "writable by group or others")
	})

	t.Run("group-writable binary is refused", func(t *testing.T) {
		expectRefused(t, exeIn(t, 0o755, 0o775), "writable by group or others")
	})

	t.Run("symlink to a binary in a bad directory is refused", func(t *testing.T) {
		target := exeIn(t, 0o777, 0o755)
		link := filepath.Join(t.TempDir(), "infrarr-agent")
		if err := os.Symlink(target, link); err != nil {
			t.Fatal(err)
		}
		expectRefused(t, link, filepath.Dir(target))
	})

	t.Run("symlink to a good binary resolves to the target", func(t *testing.T) {
		target := exeIn(t, 0o755, 0o755)
		link := filepath.Join(t.TempDir(), "infrarr-agent")
		if err := os.Symlink(target, link); err != nil {
			t.Fatal(err)
		}
		got, err := checkExecutableLocation(link)
		if err != nil {
			t.Fatal(err)
		}
		if got != target {
			t.Errorf("resolved %q, want %q", got, target)
		}
	})

	t.Run("directory owned by another user is refused", func(t *testing.T) {
		if os.Geteuid() != 0 {
			t.Skip("changing ownership needs root")
		}
		exe := exeIn(t, 0o755, 0o755)
		if err := os.Chown(filepath.Dir(exe), 12345, 12345); err != nil {
			t.Fatal(err)
		}
		expectRefused(t, exe, "owned by uid 12345")
	})

	t.Run("binary owned by another user is refused", func(t *testing.T) {
		if os.Geteuid() != 0 {
			t.Skip("changing ownership needs root")
		}
		exe := exeIn(t, 0o755, 0o755)
		if err := os.Chown(exe, 12345, 12345); err != nil {
			t.Fatal(err)
		}
		expectRefused(t, exe, "owned by uid 12345")
	})
}

func TestUpdateRefusesUnsafeLocationBeforeAnyRequest(t *testing.T) {
	if SelfUpdateDisabled {
		t.Skip("self-update is disabled in this build")
	}
	exe := exeIn(t, 0o777, 0o755)
	_, err := Update(Config{
		Owner:             "o",
		Repo:              "r",
		CurrentVersion:    "0.1.0",
		ArchiveExecutable: "infrarr-agent",
		ExecutablePath:    exe,
		HttpClient:        failingClient{t},
	})
	if err == nil || !strings.Contains(err.Error(), "refusing to update") {
		t.Fatalf("expected a refusal, got %v", err)
	}
}
