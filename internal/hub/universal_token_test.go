//go:build testing

package hub

import (
	"os"
	"path/filepath"
	"testing"

	"ganigeorgiev.com/pocketbase/dbx"
	"github.com/stretchr/testify/assert"
	"github.com/stretchr/testify/require"
)

func TestSeedUniversalToken(t *testing.T) {
	hub, testApp, err := createTestHub(t)
	require.NoError(t, err)
	defer cleanupTestHub(hub, testApp)

	user, err := createTestUser(testApp)
	require.NoError(t, err)

	storedToken := func() string {
		rec, err := testApp.FindFirstRecordByFilter("universal_tokens", "user = {:user}", dbx.Params{"user": user.Id})
		if err != nil {
			return ""
		}
		return rec.GetString("token")
	}

	t.Run("nothing set", func(t *testing.T) {
		require.NoError(t, seedUniversalToken(testApp))
		assert.Empty(t, storedToken())
	})

	t.Run("token without USER_EMAIL is ignored", func(t *testing.T) {
		t.Setenv("BESZEL_HUB_TOKEN", "env-token")
		require.NoError(t, seedUniversalToken(testApp))
		assert.Empty(t, storedToken())
	})

	t.Run("token for an unknown USER_EMAIL is ignored", func(t *testing.T) {
		t.Setenv("BESZEL_HUB_TOKEN", "env-token")
		t.Setenv("BESZEL_HUB_USER_EMAIL", "nobody@test.com")
		require.NoError(t, seedUniversalToken(testApp))
		assert.Empty(t, storedToken())
	})

	t.Run("TOKEN becomes the user's permanent token", func(t *testing.T) {
		t.Setenv("BESZEL_HUB_TOKEN", "env-token")
		t.Setenv("BESZEL_HUB_USER_EMAIL", user.Email())
		require.NoError(t, seedUniversalToken(testApp))
		assert.Equal(t, "env-token", storedToken())
	})

	t.Run("TOKEN replaces a token set in the UI", func(t *testing.T) {
		rec, err := testApp.FindFirstRecordByFilter("universal_tokens", "user = {:user}", dbx.Params{"user": user.Id})
		require.NoError(t, err)
		rec.Set("token", "ui-token")
		require.NoError(t, testApp.Save(rec))

		t.Setenv("BESZEL_HUB_TOKEN", "rotated-token")
		t.Setenv("BESZEL_HUB_USER_EMAIL", user.Email())
		require.NoError(t, seedUniversalToken(testApp))
		assert.Equal(t, "rotated-token", storedToken())

		records, err := testApp.FindAllRecords("universal_tokens", dbx.HashExp{"user": user.Id})
		require.NoError(t, err)
		assert.Len(t, records, 1)
	})

	t.Run("TOKEN_FILE skips comments and blank lines", func(t *testing.T) {
		path := filepath.Join(t.TempDir(), "token")
		require.NoError(t, os.WriteFile(path, []byte("# beszel\n\n  file-token  \n"), 0o600))
		t.Setenv("BESZEL_HUB_TOKEN_FILE", path)
		t.Setenv("BESZEL_HUB_USER_EMAIL", user.Email())
		require.NoError(t, seedUniversalToken(testApp))
		assert.Equal(t, "file-token", storedToken())
	})

	t.Run("TOKEN takes precedence over TOKEN_FILE", func(t *testing.T) {
		path := filepath.Join(t.TempDir(), "token")
		require.NoError(t, os.WriteFile(path, []byte("file-token\n"), 0o600))
		t.Setenv("BESZEL_HUB_TOKEN", "env-token")
		t.Setenv("BESZEL_HUB_TOKEN_FILE", path)
		t.Setenv("BESZEL_HUB_USER_EMAIL", user.Email())
		require.NoError(t, seedUniversalToken(testApp))
		assert.Equal(t, "env-token", storedToken())
	})

	t.Run("invalid TOKEN_FILE fails", func(t *testing.T) {
		t.Setenv("BESZEL_HUB_USER_EMAIL", user.Email())

		t.Setenv("BESZEL_HUB_TOKEN_FILE", filepath.Join(t.TempDir(), "missing"))
		assert.Error(t, seedUniversalToken(testApp))

		path := filepath.Join(t.TempDir(), "token")
		require.NoError(t, os.WriteFile(path, []byte("one\ntwo\n"), 0o600))
		t.Setenv("BESZEL_HUB_TOKEN_FILE", path)
		assert.ErrorContains(t, seedUniversalToken(testApp), "must contain a single token")
	})
}
