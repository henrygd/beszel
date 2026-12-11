package ghupdate

import (
	"archive/tar"
	"compress/gzip"
	"errors"
	"net/http"
	"os"
	"path/filepath"
	"testing"
)

func TestArchiveSuffix(t *testing.T) {
	tests := []struct {
		name                 string
		binary, goos, goarch string
		goarm, want          string
	}{
		{"armv5", "infrarr-agent", "linux", "arm", "5", "infrarr-agent_linux_armv5.tar.gz"},
		{"armv6 keeps plain arm name", "infrarr-agent", "linux", "arm", "6", "infrarr-agent_linux_arm.tar.gz"},
		{"armv7", "infrarr-agent", "linux", "arm", "7", "infrarr-agent_linux_armv7.tar.gz"},
		{"newer arm keeps plain arm name", "infrarr-agent", "linux", "arm", "8", "infrarr-agent_linux_arm.tar.gz"},
		{"unknown arm keeps plain arm name", "infrarr-agent", "linux", "arm", "", "infrarr-agent_linux_arm.tar.gz"},
		{"arm64", "infrarr-agent", "linux", "arm64", "", "infrarr-agent_linux_arm64.tar.gz"},
		{"windows", "infrarr-agent", "windows", "amd64", "", "infrarr-agent_windows_amd64.zip"},
	}

	for _, tt := range tests {
		t.Run(tt.name, func(t *testing.T) {
			if got := archiveSuffix(tt.binary, tt.goos, tt.goarch, tt.goarm); got != tt.want {
				t.Errorf("archiveSuffix() = %q, want %q", got, tt.want)
			}
		})
	}
}

func TestReleaseFindAssetByName(t *testing.T) {
	r := release{
		Assets: []*releaseAsset{
			{Name: "other-infrarr-agent_linux_arm64.tar.gz", Id: 1},
			{Name: "infrarr-agent_linux_arm64.tar.gz", Id: 2},
		},
	}

	asset, err := r.findAssetByName("infrarr-agent_linux_arm64.tar.gz")
	if err != nil {
		t.Fatalf("Expected nil, got err: %v", err)
	}
	if asset.Id != 2 {
		t.Fatalf("Expected asset with id %d, got %v", 2, asset)
	}
	if _, err := r.findAssetByName("infrarr-agent_linux_amd64.tar.gz"); err == nil {
		t.Fatal("expected a missing asset to be an error")
	}
}

func TestReleaseURLs(t *testing.T) {
	if got := latestReleaseURL("https://api.github.com/", "o", "r"); got != "https://api.github.com/repos/o/r/releases/latest" {
		t.Errorf("latestReleaseURL() = %q", got)
	}
	prefix := releaseDownloadPrefix("https://github.com", "Owner", "repo")
	for _, tc := range []struct {
		url  string
		want bool
	}{
		{"https://github.com/Owner/repo/releases/download/v0.2.0/infrarr-agent_linux_arm64.tar.gz", true},
		{"https://github.com/owner/REPO/releases/download/v0.2.0/infrarr-agent_linux_arm64.tar.gz", true},
		{"https://github.com/other/repo/releases/download/v0.2.0/infrarr-agent_linux_arm64.tar.gz", false},
		{"https://github.com/Owner/repo-fork/releases/download/v0.2.0/infrarr-agent_linux_arm64.tar.gz", false},
		{"https://github.com/Owner/repo/releases/download/../../../other/repo/releases/download/v1/a.tar.gz", false},
		{"https://github.com/Owner/repo/releases/download/v0.2.0/%2e%2e/a.tar.gz", false},
		{"https://github.com/Owner/repo/releases/download/v0.2.0/a.tar.gz?x=1", false},
		{"https://github.com.evil.example/Owner/repo/releases/download/v0.2.0/a.tar.gz", false},
		{"http://github.com/Owner/repo/releases/download/v0.2.0/a.tar.gz", false},
	} {
		if got := assetURLAllowed(tc.url, prefix); got != tc.want {
			t.Errorf("assetURLAllowed(%q) = %v, want %v", tc.url, got, tc.want)
		}
	}
}

func TestUpdateRequiresRepositoryAndVersion(t *testing.T) {
	for _, config := range []Config{
		{Repo: "r", CurrentVersion: "0.1.0"},
		{Owner: "o", CurrentVersion: "0.1.0"},
		{Owner: "o", Repo: "r", CurrentVersion: "not a version"},
	} {
		config.HttpClient = failingClient{t}
		config.ExecutablePath = filepath.Join(t.TempDir(), "infrarr-agent")
		if _, err := Update(config); err == nil {
			t.Errorf("expected Update(%+v) to fail", config)
		}
	}
}

func TestNewHTTPClientHasTimeouts(t *testing.T) {
	client := NewHTTPClient()
	if client.Timeout != requestTimeout || client.Timeout <= 0 {
		t.Errorf("overall timeout = %v", client.Timeout)
	}
	transport, ok := client.Transport.(*http.Transport)
	if !ok {
		t.Fatalf("transport is %T", client.Transport)
	}
	if transport.TLSHandshakeTimeout != tlsHandshakeTimeout || transport.ResponseHeaderTimeout != responseHeaderTimeout {
		t.Errorf("transport timeouts = %v, %v", transport.TLSHandshakeTimeout, transport.ResponseHeaderTimeout)
	}
	if transport.DialContext == nil {
		t.Error("no dial timeout")
	}
}

func TestNewStagingDir(t *testing.T) {
	t.Run("private directory next to the executable", func(t *testing.T) {
		exeDir := t.TempDir()
		if err := os.Chmod(exeDir, 0o755); err != nil {
			t.Fatal(err)
		}
		dir, err := newStagingDir(exeDir)
		if err != nil {
			t.Fatal(err)
		}
		defer os.RemoveAll(dir)
		if filepath.Dir(dir) != exeDir {
			t.Errorf("staging dir %q is not in %q", dir, exeDir)
		}
		assertMode0700(t, dir)
	})
}

func assertMode0700(t *testing.T, dir string) {
	t.Helper()
	info, err := os.Stat(dir)
	if err != nil {
		t.Fatal(err)
	}
	if info.Mode().Perm() != 0o700 {
		t.Errorf("staging dir mode = %o, want 700", info.Mode().Perm())
	}
}

type failingClient struct{ t *testing.T }

func (c failingClient) Do(req *http.Request) (*http.Response, error) {
	c.t.Errorf("unexpected request to %s", req.URL)
	return nil, errors.New("no request expected")
}

func TestExtractFailure(t *testing.T) {
	testDir := t.TempDir()

	// Test with missing zip file
	missingZipPath := filepath.Join(testDir, "missing_test.zip")
	extractedPath := filepath.Join(testDir, "zip_extract")

	if err := extract(missingZipPath, extractedPath); err == nil {
		t.Fatal("Expected Extract to fail due to missing zip file")
	}

	// Test with missing tar.gz file
	missingTarPath := filepath.Join(testDir, "missing_test.tar.gz")

	if err := extract(missingTarPath, extractedPath); err == nil {
		t.Fatal("Expected Extract to fail due to missing tar.gz file")
	}
}

func TestArchivePath(t *testing.T) {
	destDir := t.TempDir()
	for _, name := range []string{
		"",
		"..",
		filepath.Join("..", "file"),
		filepath.Join("dir", "..", "..", "file"),
		string(os.PathSeparator) + filepath.Join("tmp", "file"),
	} {
		if _, err := archivePath(destDir, name); err == nil {
			t.Errorf("expected %q to be rejected", name)
		}
	}

	name := filepath.Join("dir", "file")
	if path, err := archivePath(destDir, name); err != nil || path != filepath.Join(destDir, name) {
		t.Errorf("archivePath(%q) = %q, %v", name, path, err)
	}
}

func TestExtractTarGzRejectsPathTraversal(t *testing.T) {
	testDir := t.TempDir()
	archivePath := filepath.Join(testDir, "malicious.tar.gz")
	destDir := filepath.Join(testDir, "extract")
	escapedPath := filepath.Join(testDir, "escaped")

	archive, err := os.Create(archivePath)
	if err != nil {
		t.Fatal(err)
	}
	gz := gzip.NewWriter(archive)
	tw := tar.NewWriter(gz)
	if err := tw.WriteHeader(&tar.Header{Name: "../escaped", Mode: 0600, Size: 1}); err != nil {
		t.Fatal(err)
	}
	if _, err := tw.Write([]byte("x")); err != nil {
		t.Fatal(err)
	}
	if err := tw.Close(); err != nil {
		t.Fatal(err)
	}
	if err := gz.Close(); err != nil {
		t.Fatal(err)
	}
	if err := archive.Close(); err != nil {
		t.Fatal(err)
	}

	if err := extract(archivePath, destDir); err == nil {
		t.Fatal("expected path traversal archive to be rejected")
	}
	if _, err := os.Stat(escapedPath); !os.IsNotExist(err) {
		t.Fatalf("path traversal wrote %s", escapedPath)
	}
}
