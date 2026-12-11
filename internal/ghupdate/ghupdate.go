// Package ghupdate implements a new command to self update the current
// executable with the latest GitHub release of a given repository. This is
// based on PocketBase's ghupdate package with modifications.
package ghupdate

import (
	"context"
	"encoding/json"
	"errors"
	"fmt"
	"io"
	"log/slog"
	"net"
	"net/http"
	"net/url"
	"os"
	"os/exec"
	"path"
	"path/filepath"
	"runtime"
	"strings"
	"time"

	"github.com/blang/semver"
)

// Minimal color functions using ANSI escape codes
const (
	colorReset  = "\033[0m"
	ColorYellow = "\033[33m"
	ColorGreen  = "\033[32m"
	colorCyan   = "\033[36m"
	colorGray   = "\033[90m"
)

// buildGOARM is set by GoReleaser for agent builds. An empty value identifies
// legacy builds, which used GoReleaser's default GOARM value (ARMv6).
var buildGOARM string

func ColorPrint(color, text string) {
	fmt.Println(color + text + colorReset)
}

func ColorPrintf(color, format string, args ...any) {
	fmt.Printf(color+format+colorReset+"\n", args...)
}

// Timeouts of the default update client: connecting, TLS and waiting for
// response headers are bounded separately, and the whole request (including
// a release archive of a few tens of megabytes on a slow link) is capped.
const (
	dialTimeout           = 30 * time.Second
	tlsHandshakeTimeout   = 30 * time.Second
	responseHeaderTimeout = 60 * time.Second
	requestTimeout        = 10 * time.Minute
)

// NewHTTPClient returns the client used when Config.HttpClient is nil.
func NewHTTPClient() *http.Client {
	transport := http.DefaultTransport.(*http.Transport).Clone()
	transport.DialContext = (&net.Dialer{Timeout: dialTimeout, KeepAlive: 30 * time.Second}).DialContext
	transport.TLSHandshakeTimeout = tlsHandshakeTimeout
	transport.ResponseHeaderTimeout = responseHeaderTimeout
	return &http.Client{Transport: transport, Timeout: requestTimeout}
}

// HttpClient is a base HTTP client interface (usually used for test purposes).
type HttpClient interface {
	Do(req *http.Request) (*http.Response, error)
}

// Config defines the config options of the ghupdate plugin.
type Config struct {
	// Owner specifies the account owner of the repository. Required.
	Owner string

	// Repo specifies the name of the repository. Required.
	Repo string

	// ArchiveExecutable specifies the name of the executable file in the release
	// archive (an additional ".exe" check is also performed as a fallback).
	ArchiveExecutable string

	// CurrentVersion is the version releases are compared against. Required.
	CurrentVersion string

	// Optional context to use when fetching and downloading the latest release.
	Context context.Context

	// The HTTP client to use when fetching and downloading the latest release.
	// Defaults to NewHTTPClient().
	HttpClient HttpClient

	// ExecutablePath is the file to replace. Defaults to the running executable.
	ExecutablePath string

	// APIBaseURL is the GitHub API base URL. Defaults to DefaultAPIBaseURL.
	APIBaseURL string

	// DownloadBaseURL is the base URL release assets must be downloaded from:
	// an asset is accepted only under <DownloadBaseURL>/<Owner>/<Repo>/releases/download/.
	// Defaults to DefaultDownloadBaseURL.
	DownloadBaseURL string
}

const (
	// DefaultAPIBaseURL is the GitHub API base URL.
	DefaultAPIBaseURL = "https://api.github.com"
	// DefaultDownloadBaseURL is the base URL of GitHub release downloads.
	DefaultDownloadBaseURL = "https://github.com"
)

type updater struct {
	config Config
}

// ErrSelfUpdateDisabled is returned by Update when the binary was built with
// the no_self_update build tag.
var ErrSelfUpdateDisabled = errors.New("self-update is disabled in this build; update it the way it was installed (pull a new container image, or use your package manager)")

func Update(config Config) (updated bool, err error) {
	if SelfUpdateDisabled {
		return false, ErrSelfUpdateDisabled
	}

	p := &updater{config: config}

	return p.update()
}

func (p *updater) update() (updated bool, err error) {
	if p.config.Owner == "" || p.config.Repo == "" {
		return false, errors.New("the repository to update from is not set")
	}

	currentVersion, err := semver.ParseTolerant(p.config.CurrentVersion)
	if err != nil {
		return false, fmt.Errorf("invalid current version %q: %w", p.config.CurrentVersion, err)
	}

	// Check where the executable lives before anything is downloaded: root
	// replaces it, so nobody else may be able to write it or its directory.
	oldExec := p.config.ExecutablePath
	if oldExec == "" {
		if oldExec, err = os.Executable(); err != nil {
			return false, err
		}
	}
	if oldExec, err = checkExecutableLocation(oldExec); err != nil {
		return false, err
	}

	ColorPrint(ColorYellow, "Fetching release information...")

	if p.config.Context == nil {
		p.config.Context = context.Background()
	}

	if p.config.HttpClient == nil {
		p.config.HttpClient = NewHTTPClient()
	}

	if p.config.APIBaseURL == "" {
		p.config.APIBaseURL = DefaultAPIBaseURL
	}

	if p.config.DownloadBaseURL == "" {
		p.config.DownloadBaseURL = DefaultDownloadBaseURL
	}

	var latest *release

	apiURL := latestReleaseURL(p.config.APIBaseURL, p.config.Owner, p.config.Repo)

	latest, err = FetchLatestRelease(p.config.Context, p.config.HttpClient, apiURL)
	if err != nil {
		return false, err
	}

	newVersion, err := semver.ParseTolerant(latest.Tag)
	if err != nil {
		return false, fmt.Errorf("invalid release tag %q: %w", latest.Tag, err)
	}

	if newVersion.LTE(currentVersion) {
		ColorPrintf(ColorGreen, "You already have the latest version %s.", p.config.CurrentVersion)
		return false, nil
	}

	asset, err := latest.findAssetByName(ArchiveName(p.config.ArchiveExecutable))
	if err != nil {
		return false, err
	}

	// Only accept an asset published by the repository the update was asked
	// from, whatever the release metadata says.
	downloadPrefix := releaseDownloadPrefix(p.config.DownloadBaseURL, p.config.Owner, p.config.Repo)
	if !assetURLAllowed(asset.DownloadUrl, downloadPrefix) {
		return false, fmt.Errorf("refusing to download %q: it is not a release asset of %s/%s", asset.DownloadUrl, p.config.Owner, p.config.Repo)
	}

	releaseDir, err := newStagingDir(filepath.Dir(oldExec))
	if err != nil {
		return false, fmt.Errorf("failed to create update directory: %w", err)
	}
	defer os.RemoveAll(releaseDir)

	ColorPrintf(ColorYellow, "Downloading %s...", asset.Name)

	// download the release asset
	assetPath, err := archivePath(releaseDir, asset.Name)
	if err != nil {
		return false, err
	}
	if err := downloadFile(p.config.Context, p.config.HttpClient, asset.DownloadUrl, assetPath); err != nil {
		return false, err
	}
	ColorPrint(ColorYellow, "Verifying checksum...")
	if err := verifyAssetChecksum(assetPath, asset.Digest); err != nil {
		return false, err
	}

	ColorPrintf(ColorYellow, "Extracting %s...", asset.Name)

	extractDir := filepath.Join(releaseDir, "extracted")

	// Extract the archive (automatically detects format)
	if err := extract(assetPath, extractDir); err != nil {
		return false, err
	}

	ColorPrint(ColorYellow, "Replacing the executable...")

	renamedOldExec := oldExec + ".old"
	defer os.Remove(renamedOldExec)

	newExec := filepath.Join(extractDir, p.config.ArchiveExecutable)
	if _, err := os.Stat(newExec); err != nil {
		// try again with an .exe extension
		newExec = newExec + ".exe"
		if _, fallbackErr := os.Stat(newExec); fallbackErr != nil {
			return false, fmt.Errorf("the executable in the extracted path is missing or it is inaccessible: %v, %v", err, fallbackErr)
		}
	}

	// rename the current executable
	if err := os.Rename(oldExec, renamedOldExec); err != nil {
		return false, fmt.Errorf("failed to rename the current executable: %w", err)
	}

	tryToRevertExecChanges := func() {
		if revertErr := os.Rename(renamedOldExec, oldExec); revertErr != nil {
			slog.Debug(
				"Failed to revert executable",
				slog.String("old", renamedOldExec),
				slog.String("new", oldExec),
				slog.String("error", revertErr.Error()),
			)
		}
	}

	// replace with the extracted binary
	if err := os.Rename(newExec, oldExec); err != nil {
		// If rename fails due to cross-device link, try copying instead
		if isCrossDeviceError(err) {
			if err := copyFile(newExec, oldExec); err != nil {
				tryToRevertExecChanges()
				return false, fmt.Errorf("failed replacing the executable: %w", err)
			}
		} else {
			tryToRevertExecChanges()
			return false, fmt.Errorf("failed replacing the executable: %w", err)
		}
	}

	ColorPrint(colorGray, "---")
	ColorPrint(ColorGreen, "Update completed successfully!")

	// print the release notes
	if latest.Body != "" {
		fmt.Print("\n")
		releaseNotes := strings.TrimSpace(strings.Replace(latest.Body, "> _To update the prebuilt executable you can run `./"+p.config.ArchiveExecutable+" update`._", "", 1))
		ColorPrint(colorCyan, releaseNotes)
		fmt.Print("\n")
	}

	return true, nil
}

func FetchLatestRelease(ctx context.Context, client HttpClient, releaseURL string) (*release, error) {
	if releaseURL == "" {
		return nil, errors.New("no release URL")
	}

	req, err := http.NewRequestWithContext(ctx, "GET", releaseURL, nil)
	if err != nil {
		return nil, err
	}

	res, err := client.Do(req)
	if err != nil {
		return nil, err
	}
	defer res.Body.Close()

	rawBody, err := io.ReadAll(res.Body)
	if err != nil {
		return nil, err
	}

	// http.Client doesn't treat non 2xx responses as error
	if res.StatusCode >= 400 {
		return nil, fmt.Errorf(
			"(%d) failed to fetch latest releases:\n%s",
			res.StatusCode,
			string(rawBody),
		)
	}

	result := &release{}
	if err := json.Unmarshal(rawBody, result); err != nil {
		return nil, err
	}

	return result, nil
}

func downloadFile(
	ctx context.Context,
	client HttpClient,
	downloadURL string,
	destPath string,
) error {
	req, err := http.NewRequestWithContext(ctx, "GET", downloadURL, nil)
	if err != nil {
		return err
	}

	res, err := client.Do(req)
	if err != nil {
		return err
	}
	defer res.Body.Close()

	// http.Client doesn't treat non 2xx responses as error
	if res.StatusCode >= 400 {
		return fmt.Errorf("(%d) failed to send download file request", res.StatusCode)
	}

	// ensure that the dest parent dir(s) exist
	if err := os.MkdirAll(filepath.Dir(destPath), os.ModePerm); err != nil {
		return err
	}

	dest, err := os.Create(destPath)
	if err != nil {
		return err
	}
	defer dest.Close()

	if _, err := io.Copy(dest, res.Body); err != nil {
		return err
	}

	return nil
}

// newStagingDir creates the private (0700) directory a release is downloaded
// and unpacked in, next to the executable so the final rename stays on one
// filesystem. checkExecutableLocation has already made sure that only the
// owner may write in exeDir. Never a data directory the service user can
// write to.
func newStagingDir(exeDir string) (string, error) {
	dir, err := os.MkdirTemp(exeDir, ".update-")
	if err != nil {
		return "", err
	}
	if err := os.Chmod(dir, 0o700); err != nil {
		os.RemoveAll(dir)
		return "", err
	}
	return dir, nil
}

// isCrossDeviceError checks if the error is due to a cross-device link
func isCrossDeviceError(err error) bool {
	return err != nil && (strings.Contains(err.Error(), "cross-device") ||
		strings.Contains(err.Error(), "EXDEV"))
}

// copyFile copies a file from src to dst, preserving permissions
func copyFile(src, dst string) error {
	sourceFile, err := os.Open(src)
	if err != nil {
		return err
	}
	defer sourceFile.Close()

	destFile, err := os.Create(dst)
	if err != nil {
		return err
	}
	defer destFile.Close()

	// Copy the file contents
	if _, err := io.Copy(destFile, sourceFile); err != nil {
		return err
	}

	// Preserve the original file permissions
	sourceInfo, err := sourceFile.Stat()
	if err != nil {
		return err
	}

	return destFile.Chmod(sourceInfo.Mode())
}

// ArchiveName returns the name of the release archive for this platform.
func ArchiveName(binaryName string) string {
	return archiveSuffix(binaryName, runtime.GOOS, runtime.GOARCH, buildGOARM)
}

func archiveSuffix(binaryName, goos, goarch, goarm string) string {
	if goos == "windows" {
		return fmt.Sprintf("%s_%s_%s.zip", binaryName, goos, goarch)
	}
	// Use glibc build on glibc systems (includes NVML support via purego)
	if goos == "linux" && goarch == "amd64" && isGlibc() {
		return fmt.Sprintf("%s_%s_%s_glibc.tar.gz", binaryName, goos, goarch)
	}
	armSuffix := ""
	if goarch == "arm" && (goarm == "5" || goarm == "7") {
		armSuffix = "v" + goarm
	}
	return fmt.Sprintf("%s_%s_%s%s.tar.gz", binaryName, goos, goarch, armSuffix)
}

func isGlibc() bool {
	for _, path := range []string{
		"/lib64/ld-linux-x86-64.so.2",                // common on many distros
		"/lib/x86_64-linux-gnu/ld-linux-x86-64.so.2", // Debian/Ubuntu
		"/lib/ld-linux-x86-64.so.2",                  // alternate
	} {
		if _, err := os.Stat(path); err == nil {
			return true
		}
	}
	// Fallback to ldd output when present (musl ldd reports musl, glibc reports GNU libc/glibc).
	if lddPath, err := exec.LookPath("ldd"); err == nil {
		out, err := exec.Command(lddPath, "--version").CombinedOutput()
		if err == nil {
			s := strings.ToLower(string(out))
			if strings.Contains(s, "gnu libc") || strings.Contains(s, "glibc") {
				return true
			}
		}
	}
	return false
}

func latestReleaseURL(apiBaseURL, owner, repo string) string {
	return fmt.Sprintf("%s/repos/%s/%s/releases/latest", strings.TrimRight(apiBaseURL, "/"), url.PathEscape(owner), url.PathEscape(repo))
}

func releaseDownloadPrefix(downloadBaseURL, owner, repo string) string {
	return fmt.Sprintf("%s/%s/%s/releases/download/", strings.TrimRight(downloadBaseURL, "/"), url.PathEscape(owner), url.PathEscape(repo))
}

// assetURLAllowed reports whether rawURL is a plain URL (no dot segments,
// escapes, query or fragment) under prefix.
func assetURLAllowed(rawURL, prefix string) bool {
	u, err := url.Parse(rawURL)
	if err != nil || u.RawPath != "" || u.RawQuery != "" || u.Fragment != "" || u.User != nil {
		return false
	}
	if path.Clean(u.Path) != u.Path {
		return false
	}
	return hasPrefixFold(rawURL, prefix)
}

// hasPrefixFold reports whether s begins with prefix, ignoring case: GitHub
// owner and repository names are case-insensitive.
func hasPrefixFold(s, prefix string) bool {
	return len(s) >= len(prefix) && strings.EqualFold(s[:len(prefix)], prefix)
}
