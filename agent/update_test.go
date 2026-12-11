//go:build testing

package agent

import (
	"archive/tar"
	"bytes"
	"compress/gzip"
	"crypto/sha256"
	"encoding/hex"
	"encoding/json"
	"net/http"
	"net/http/httptest"
	"os"
	"path/filepath"
	"runtime"
	"strings"
	"sync"
	"testing"

	"github.com/henrygd/beszel/internal/ghupdate"
	"github.com/stretchr/testify/assert"
	"github.com/stretchr/testify/require"
)

// fakeReleases serves a GitHub-like latest-release endpoint and the asset
// downloads, recording every path it is asked for.
type fakeReleases struct {
	mu         sync.Mutex
	requests   []string
	server     *httptest.Server
	onDownload func() // called while an asset is being served, if set
}

func (f *fakeReleases) paths() []string {
	f.mu.Lock()
	defer f.mu.Unlock()
	return append([]string(nil), f.requests...)
}

// newFakeReleases publishes one release tagged tag whose assets are
// assetNames; downloadRepo is the owner/repo the download URLs point at.
func newFakeReleases(t *testing.T, tag, downloadRepo string, assets map[string][]byte) *fakeReleases {
	t.Helper()
	f := &fakeReleases{}
	mux := http.NewServeMux()
	f.server = httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		f.mu.Lock()
		f.requests = append(f.requests, r.URL.Path)
		f.mu.Unlock()
		mux.ServeHTTP(w, r)
	}))
	t.Cleanup(f.server.Close)

	type asset struct {
		Name        string `json:"name"`
		DownloadUrl string `json:"browser_download_url"`
		Digest      string `json:"digest"`
	}
	var list []asset
	for name, body := range assets {
		sum := sha256.Sum256(body)
		list = append(list, asset{
			Name:        name,
			DownloadUrl: f.server.URL + "/" + downloadRepo + "/releases/download/" + tag + "/" + name,
			Digest:      "sha256:" + hex.EncodeToString(sum[:]),
		})
		mux.HandleFunc("/"+downloadRepo+"/releases/download/"+tag+"/"+name, func(w http.ResponseWriter, _ *http.Request) {
			if f.onDownload != nil {
				f.onDownload()
			}
			_, _ = w.Write(body)
		})
	}
	mux.HandleFunc("/repos/", func(w http.ResponseWriter, _ *http.Request) {
		_ = json.NewEncoder(w).Encode(map[string]any{"tag_name": tag, "assets": list})
	})
	return f
}

func tarGz(t *testing.T, name string, content []byte) []byte {
	t.Helper()
	var buf bytes.Buffer
	gz := gzip.NewWriter(&buf)
	tw := tar.NewWriter(gz)
	require.NoError(t, tw.WriteHeader(&tar.Header{Name: name, Mode: 0755, Size: int64(len(content))}))
	_, err := tw.Write(content)
	require.NoError(t, err)
	require.NoError(t, tw.Close())
	require.NoError(t, gz.Close())
	return buf.Bytes()
}

// fakeExecutable creates the file the update replaces, inside a temp dir.
func fakeExecutable(t *testing.T) string {
	t.Helper()
	path := filepath.Join(t.TempDir(), "infrarr-agent")
	require.NoError(t, os.WriteFile(path, []byte("old binary"), 0755))
	return path
}

func testUpdateOptions(f *fakeReleases, owner, repo, exe string) updateOptions {
	return updateOptions{
		owner:           owner,
		repo:            repo,
		apiBaseURL:      f.server.URL,
		downloadBaseURL: f.server.URL,
		httpClient:      f.server.Client(),
		executablePath:  exe,
	}
}

func TestUpdateRefusesWithoutBuildRepo(t *testing.T) {
	f := newFakeReleases(t, "v0.2.0", "o/r", nil)

	for _, tc := range []struct {
		name, owner, repo string
		missing           []string
	}{
		{"both empty", "", "", []string{"UpdateOwner", "UpdateRepo"}},
		{"owner empty", "", "r", []string{"UpdateOwner"}},
		{"repo empty", "o", "", []string{"UpdateRepo"}},
	} {
		t.Run(tc.name, func(t *testing.T) {
			exe := fakeExecutable(t)
			updated, err := selfUpdate(testUpdateOptions(f, tc.owner, tc.repo, exe))
			require.Error(t, err)
			assert.False(t, updated)
			for _, name := range tc.missing {
				assert.Contains(t, err.Error(), name)
			}
			assert.Contains(t, err.Error(), "-ldflags")
			content, readErr := os.ReadFile(exe)
			require.NoError(t, readErr)
			assert.Equal(t, "old binary", string(content))
		})
	}
	assert.Empty(t, f.paths(), "no request may be made without a build repository")
}

func TestUpdateDisabledInNoSelfUpdateBuilds(t *testing.T) {
	if !ghupdate.SelfUpdateDisabled {
		t.Skip("run with -tags no_self_update")
	}
	owner, repo := UpdateOwner, UpdateRepo
	t.Cleanup(func() { UpdateOwner, UpdateRepo = owner, repo })
	UpdateOwner, UpdateRepo = "o", "r"
	assert.ErrorIs(t, Update(), ghupdate.ErrSelfUpdateDisabled)
}

func TestUpdateRefusesWithoutBuildRepoThroughUpdate(t *testing.T) {
	if ghupdate.SelfUpdateDisabled {
		t.Skip("self-update is disabled in this build")
	}
	// The public entry point reads the build variables; clear them for this test.
	owner, repo := UpdateOwner, UpdateRepo
	t.Cleanup(func() { UpdateOwner, UpdateRepo = owner, repo })
	UpdateOwner, UpdateRepo = "", ""

	err := Update()
	require.Error(t, err)
	assert.Contains(t, err.Error(), "UpdateOwner")
}

func TestUpdateUsesBuildRepoAndOwnVersion(t *testing.T) {
	archive := ghupdate.ArchiveName("infrarr-agent")
	assert.True(t, strings.HasPrefix(archive, "infrarr-agent_"+runtime.GOOS+"_"+runtime.GOARCH), archive)
	assert.True(t, strings.HasSuffix(archive, ".tar.gz"), archive)

	newBinary := []byte("new infrarr-agent binary")
	// v0.2.0 is newer than the agent version (0.1.0) but older than the
	// protocol version (0.21.2): it is installed only if the agent compares
	// against its own version. The upstream-named asset must be ignored.
	f := newFakeReleases(t, "v0.2.0", "o/r", map[string][]byte{
		archive: tarGz(t, "infrarr-agent", newBinary),
		"beszel-agent_" + runtime.GOOS + "_" + runtime.GOARCH + ".tar.gz": tarGz(t, "beszel-agent", []byte("wrong")),
	})
	exe := fakeExecutable(t)
	// The service user can write to the data directory; the release must
	// never be staged there.
	dataDir := t.TempDir()
	t.Setenv("INFRARR_AGENT_DATA_DIR", dataDir)
	var staging []string
	f.onDownload = func() {
		staging, _ = filepath.Glob(filepath.Join(filepath.Dir(exe), ".update-*"))
		for _, dir := range staging {
			info, err := os.Stat(dir)
			if assert.NoError(t, err) {
				assert.Equal(t, os.FileMode(0o700), info.Mode().Perm(), "staging directory must be private")
			}
		}
		entries, err := os.ReadDir(dataDir)
		assert.NoError(t, err)
		assert.Empty(t, entries, "nothing may be staged in the data directory")
	}

	updated, err := selfUpdate(testUpdateOptions(f, "o", "r", exe))
	require.NoError(t, err)
	assert.True(t, updated)
	assert.Len(t, staging, 1, "the release is staged next to the executable")
	leftovers, _ := filepath.Glob(filepath.Join(filepath.Dir(exe), ".update-*"))
	assert.Empty(t, leftovers, "the staging directory is removed")

	content, err := os.ReadFile(exe)
	require.NoError(t, err)
	assert.Equal(t, string(newBinary), string(content))
	assert.Equal(t, []string{
		"/repos/o/r/releases/latest",
		"/o/r/releases/download/v0.2.0/" + archive,
	}, f.paths())
}

func TestUpdateKeepsCurrentWhenNotNewer(t *testing.T) {
	archive := ghupdate.ArchiveName("infrarr-agent")
	f := newFakeReleases(t, "v0.1.0", "o/r", map[string][]byte{
		archive: tarGz(t, "infrarr-agent", []byte("same version")),
	})
	exe := fakeExecutable(t)

	updated, err := selfUpdate(testUpdateOptions(f, "o", "r", exe))
	require.NoError(t, err)
	assert.False(t, updated)
	content, err := os.ReadFile(exe)
	require.NoError(t, err)
	assert.Equal(t, "old binary", string(content))
	assert.Equal(t, []string{"/repos/o/r/releases/latest"}, f.paths())
}

func TestUpdateRefusesAssetFromAnotherRepository(t *testing.T) {
	archive := ghupdate.ArchiveName("infrarr-agent")
	// The release of o/r lists an asset whose download URL belongs to another repository.
	f := newFakeReleases(t, "v0.2.0", "other/repo", map[string][]byte{
		archive: tarGz(t, "infrarr-agent", []byte("foreign")),
	})
	exe := fakeExecutable(t)

	updated, err := selfUpdate(testUpdateOptions(f, "o", "r", exe))
	require.Error(t, err)
	assert.False(t, updated)
	content, readErr := os.ReadFile(exe)
	require.NoError(t, readErr)
	assert.Equal(t, "old binary", string(content))
	assert.Equal(t, []string{"/repos/o/r/releases/latest"}, f.paths(), "the foreign asset must not be downloaded")
}
