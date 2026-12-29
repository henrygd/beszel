//go:build windows

//go:generate dotnet build -c Release lhm/beszel_lhm.csproj

package agent

import (
	"bufio"
	"context"
	"embed"
	"errors"
	"fmt"
	"io"
	"io/fs"
	"log/slog"
	"math"
	"os"
	"os/exec"
	"path"
	"path/filepath"
	"strconv"
	"strings"
	"sync"
	"time"

	"github.com/henrygd/beszel"
	"github.com/shirou/gopsutil/v4/sensors"
)

// Note: This is always called from Agent.gatherStats() which holds Agent.Lock(),
// so no internal concurrency protection is needed.

// lhmProcess is a wrapper around the LHM .NET process.
type lhmProcess struct {
	cmd                  *exec.Cmd
	stdin                io.WriteCloser
	stdout               io.ReadCloser
	scanner              *bufio.Scanner
	isRunning            bool
	stoppedNoSensors     bool
	consecutiveNoSensors uint8
	execPath             string
	tempDir              string
}

//go:embed all:lhm/bin/Release/net48
var lhmFs embed.FS

var (
	beszelLhm     *lhmProcess
	beszelLhmOnce sync.Once
	useLHM        = os.Getenv("LHM") == "true"
)

var errNoSensors = errors.New("no sensors found (try running as admin with LHM=true)")

// lhmFanReadings holds the fan speeds from the latest LHM sensor read. LHM reports
// fans alongside temperatures, and a timed-out read may still finish in the background.
type lhmFanReadings struct {
	mu  sync.Mutex
	rpm map[string]uint16
}

var lhmFans lhmFanReadings

func (f *lhmFanReadings) set(rpm map[string]uint16) {
	f.mu.Lock()
	f.rpm = rpm
	f.mu.Unlock()
}

// take returns the latest readings and clears them, so a failed or skipped
// temperature read never reports the same fan speeds twice.
func (f *lhmFanReadings) take() map[string]uint16 {
	f.mu.Lock()
	defer f.mu.Unlock()
	rpm := f.rpm
	f.rpm = nil
	return rpm
}

// parseLHMFan parses the name and value of a "fan|<name>|<rpm>" line from the LHM helper.
func parseLHMFan(name, value string) (string, uint16, bool) {
	name = strings.TrimSpace(name)
	rpm, err := strconv.ParseFloat(strings.TrimSpace(value), 64)
	if name == "" || err != nil || math.IsNaN(rpm) || rpm < 0 {
		return "", 0, false
	}
	return name, uint16(min(math.Round(rpm), math.MaxUint16)), true
}

// lhmDirPrefix starts the name of the folder the LHM helper is extracted to.
// The folder is named after the agent version, so each release extracts its own
// helper and never overwrites one that may still be running or locked.
const lhmDirPrefix = "lhm-"

// helperExts are the file types extracted from the embedded LHM directory. Old
// releases extracted these straight into the beszel temp directory.
var helperExts = map[string]struct{}{
	".exe": {}, ".dll": {}, ".config": {}, ".pdb": {}, ".xml": {}, ".sys": {},
}

// removeOutdatedLHM deletes LHM helpers left in baseDir by other agent versions:
// other lhm-* folders, and the files older releases extracted directly into
// baseDir. It's best effort, so errors (such as a helper that is still running
// and locked) are ignored. Other folders, like smartmontools, are left alone.
func removeOutdatedLHM(baseDir, keep string) {
	entries, err := os.ReadDir(baseDir)
	if err != nil {
		return
	}
	for _, entry := range entries {
		name := entry.Name()
		if entry.IsDir() {
			if strings.HasPrefix(name, lhmDirPrefix) && name != keep {
				os.RemoveAll(filepath.Join(baseDir, name))
			}
			continue
		}
		if _, ok := helperExts[strings.ToLower(filepath.Ext(name))]; ok && entry.Type().IsRegular() {
			os.Remove(filepath.Join(baseDir, name))
		}
	}
}

// newlhmProcess copies the embedded LHM executable to a temporary directory and starts it.
func newlhmProcess() (*lhmProcess, error) {
	baseDir := filepath.Join(os.TempDir(), "beszel")
	destDir := filepath.Join(baseDir, lhmDirPrefix+beszel.Version)
	execPath := filepath.Join(destDir, "beszel_lhm.exe")

	if err := os.MkdirAll(destDir, 0755); err != nil {
		return nil, fmt.Errorf("failed to create temp directory: %w", err)
	}

	// Copy the files that don't exist, not only when the executable is missing: temp
	// cleaners skip files in use, so they can leave the .exe but delete its DLLs, and
	// the helper then crashes on every start.
	if err := copyMissingFiles(lhmFs, "lhm/bin/Release/net48", destDir); err != nil {
		return nil, fmt.Errorf("failed to copy embedded directory: %w", err)
	}
	removeOutdatedLHM(baseDir, filepath.Base(destDir))

	lhm := &lhmProcess{
		execPath: execPath,
		tempDir:  destDir,
	}

	if err := lhm.startProcess(); err != nil {
		return nil, fmt.Errorf("failed to start process: %w", err)
	}

	return lhm, nil
}

// startProcess starts the external LHM process
func (lhm *lhmProcess) startProcess() error {
	// Clean up any existing process
	lhm.cleanupProcess()

	cmd := exec.Command(lhm.execPath)
	stdin, err := cmd.StdinPipe()
	if err != nil {
		return err
	}

	stdout, err := cmd.StdoutPipe()
	if err != nil {
		stdin.Close()
		return err
	}

	if err := cmd.Start(); err != nil {
		stdin.Close()
		stdout.Close()
		return err
	}

	// Update process state
	lhm.cmd = cmd
	lhm.stdin = stdin
	lhm.stdout = stdout
	lhm.scanner = bufio.NewScanner(stdout)
	lhm.isRunning = true

	// Give process a moment to initialize
	time.Sleep(100 * time.Millisecond)

	return nil
}

// cleanupProcess terminates the process and closes resources but preserves files
func (lhm *lhmProcess) cleanupProcess() {
	lhm.isRunning = false

	if lhm.cmd != nil && lhm.cmd.Process != nil {
		lhm.cmd.Process.Kill()
		lhm.cmd.Wait()
	}

	if lhm.stdin != nil {
		lhm.stdin.Close()
		lhm.stdin = nil
	}
	if lhm.stdout != nil {
		lhm.stdout.Close()
		lhm.stdout = nil
	}

	lhm.cmd = nil
	lhm.scanner = nil
	lhm.stoppedNoSensors = false
	lhm.consecutiveNoSensors = 0
}

func (lhm *lhmProcess) getTemps(ctx context.Context) (temps []sensors.TemperatureStat, err error) {
	if !useLHM || lhm.stoppedNoSensors {
		// Fall back to gopsutil if we can't get sensors from LHM
		return sensors.TemperaturesWithContext(ctx)
	}

	// Start process if it's not running
	if !lhm.isRunning || lhm.stdin == nil || lhm.scanner == nil {
		err := lhm.startProcess()
		if err != nil {
			return temps, err
		}
	}

	// Send command to process
	_, err = fmt.Fprintln(lhm.stdin, "getTemps")
	if err != nil {
		lhm.isRunning = false
		return temps, fmt.Errorf("failed to send command: %w", err)
	}

	// Read all sensor lines until we hit an empty line or EOF
	fans := make(map[string]uint16)
	for lhm.scanner.Scan() {
		line := strings.TrimSpace(lhm.scanner.Text())
		if line == "" {
			break
		}

		parts := strings.Split(line, "|")
		if len(parts) == 3 && parts[0] == "fan" {
			if name, rpm, ok := parseLHMFan(parts[1], parts[2]); ok {
				fans[name] = rpm
			} else {
				slog.Debug("Invalid fan sensor", "line", line)
			}
			continue
		}
		if len(parts) != 2 {
			slog.Debug("Invalid sensor format", "line", line)
			continue
		}

		name := strings.TrimSpace(parts[0])
		valueStr := strings.TrimSpace(parts[1])

		value, err := strconv.ParseFloat(valueStr, 64)
		if err != nil {
			slog.Debug("Failed to parse sensor", "err", err, "line", line)
			continue
		}

		if name == "" || value <= 0 || value > 150 {
			slog.Debug("Invalid sensor", "name", name, "val", value, "line", line)
			continue
		}

		temps = append(temps, sensors.TemperatureStat{
			SensorKey:   name,
			Temperature: value,
		})
	}

	if err := lhm.scanner.Err(); err != nil {
		lhm.isRunning = false
		return temps, err
	}

	lhmFans.set(fans)

	// Handle no sensors case
	if len(temps) == 0 && len(fans) == 0 {
		lhm.consecutiveNoSensors++
		if lhm.consecutiveNoSensors >= 3 {
			slog.Warn(errNoSensors.Error())
			lhm.cleanup()
			// cleanup resets this, so set it afterwards
			lhm.stoppedNoSensors = true
		}
		return sensors.TemperaturesWithContext(ctx)
	}

	lhm.consecutiveNoSensors = 0

	if len(temps) == 0 {
		return sensors.TemperaturesWithContext(ctx)
	}
	return temps, nil
}

// getSensorTemps is a variable so tests can replace the platform sensor collector.
var getSensorTemps = getWindowsSensorTemps

// getWindowsSensorTemps attempts to pull sensor temperatures from the embedded LHM process.
// NB: LibreHardwareMonitorLib requires admin privileges to access all available sensors.
func getWindowsSensorTemps(ctx context.Context) (temps []sensors.TemperatureStat, err error) {
	defer func() {
		if err != nil {
			slog.Debug("Error reading sensors", "err", err)
		}
	}()

	if !useLHM {
		return sensors.TemperaturesWithContext(ctx)
	}

	// Initialize process once
	beszelLhmOnce.Do(func() {
		beszelLhm, err = newlhmProcess()
	})

	if err != nil {
		return temps, fmt.Errorf("failed to initialize lhm: %w", err)
	}

	if beszelLhm == nil {
		return temps, fmt.Errorf("lhm not available")
	}

	return beszelLhm.getTemps(ctx)
}

// cleanup terminates the process and closes resources
func (lhm *lhmProcess) cleanup() {
	lhm.cleanupProcess()
	if lhm.tempDir != "" {
		os.RemoveAll(lhm.tempDir)
	}
}

// copyMissingFiles copies the files in srcPath that don't exist in destPath yet
func copyMissingFiles(fsys fs.FS, srcPath, destPath string) error {
	entries, err := fs.ReadDir(fsys, srcPath)
	if err != nil {
		return err
	}
	if err := os.MkdirAll(destPath, 0755); err != nil {
		return err
	}

	for _, entry := range entries {
		srcEntryPath := path.Join(srcPath, entry.Name())
		destEntryPath := filepath.Join(destPath, entry.Name())

		if entry.IsDir() {
			if err := copyMissingFiles(fsys, srcEntryPath, destEntryPath); err != nil {
				return err
			}
			continue
		}

		if _, err := os.Stat(destEntryPath); err == nil {
			continue
		}

		data, err := fs.ReadFile(fsys, srcEntryPath)
		if err != nil {
			return err
		}

		if err := os.WriteFile(destEntryPath, data, 0755); err != nil {
			return err
		}
	}

	return nil
}
