//go:build windows

package agent

import (
	_ "embed"
	"fmt"
	"os"
	"path/filepath"
)

//go:embed smartmontools/smartctl.exe
var embeddedSmartctl []byte

// ensureEmbeddedSmartctl extracts the embedded smartctl to the temp folder and returns its path.
func ensureEmbeddedSmartctl() (string, error) {
	destDir := filepath.Join(os.TempDir(), "beszel", "smartmontools")
	if err := os.MkdirAll(destDir, 0o755); err != nil {
		return "", fmt.Errorf("failed to create smartctl directory: %w", err)
	}

	destPath := filepath.Join(destDir, "smartctl.exe")
	if err := os.WriteFile(destPath, embeddedSmartctl, 0o755); err != nil {
		return "", fmt.Errorf("failed to write embedded smartctl: %w", err)
	}
	return destPath, nil
}
