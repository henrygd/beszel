//go:build testing

package hub_test

import (
	"net/http"
	"net/http/httptest"
	"testing"

	beszelTests "github.com/henrygd/beszel/internal/tests"
	"github.com/stretchr/testify/assert"
	"github.com/stretchr/testify/require"
)

func TestOIDCDisabledByDefault(t *testing.T) {
	hub, _ := beszelTests.NewTestHub(t.TempDir())
	defer hub.Cleanup()

	usersCollection, err := hub.FindCollectionByNameOrId("users")
	require.NoError(t, err)
	_, exists := usersCollection.OAuth2.GetProviderConfig("oidc")
	assert.False(t, exists)
}

func TestOIDCExplicitEndpoints(t *testing.T) {
	t.Setenv("OIDC_ENABLED", "true")
	t.Setenv("OIDC_CLIENT_ID", "beszel")
	t.Setenv("OIDC_CLIENT_SECRET", "secret")
	t.Setenv("OIDC_AUTH_URL", "https://sso.example.com/authorize")
	t.Setenv("OIDC_TOKEN_URL", "https://sso.example.com/token")
	t.Setenv("OIDC_USERINFO_URL", "https://sso.example.com/userinfo")
	t.Setenv("OIDC_DISPLAY_NAME", "Example SSO")

	hub, _ := beszelTests.NewTestHub(t.TempDir())
	defer hub.Cleanup()

	usersCollection, err := hub.FindCollectionByNameOrId("users")
	require.NoError(t, err)
	assert.True(t, usersCollection.OAuth2.Enabled)

	provider, exists := usersCollection.OAuth2.GetProviderConfig("oidc")
	require.True(t, exists)
	assert.Equal(t, "Example SSO", provider.DisplayName)
	assert.Equal(t, "beszel", provider.ClientId)
	assert.Equal(t, "secret", provider.ClientSecret)
	assert.Equal(t, "https://sso.example.com/authorize", provider.AuthURL)
	assert.Equal(t, "https://sso.example.com/token", provider.TokenURL)
	assert.Equal(t, "https://sso.example.com/userinfo", provider.UserInfoURL)
	require.NotNil(t, provider.PKCE)
	assert.True(t, *provider.PKCE)
}

// issuerServer serves a minimal OIDC discovery document.
func issuerServer(t *testing.T) *httptest.Server {
	t.Helper()
	return httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		assert.Equal(t, "/.well-known/openid-configuration", r.URL.Path)
		w.Header().Set("Content-Type", "application/json")
		w.Write([]byte(`{
			"authorization_endpoint": "https://sso.example.com/authorize",
			"token_endpoint": "https://sso.example.com/token",
			"userinfo_endpoint": "https://sso.example.com/userinfo"
		}`))
	}))
}

func TestOIDCDiscovery(t *testing.T) {
	issuer := issuerServer(t)
	defer issuer.Close()

	t.Setenv("OIDC_ENABLED", "true")
	t.Setenv("OIDC_CLIENT_ID", "beszel")
	t.Setenv("OIDC_CLIENT_SECRET", "secret")
	t.Setenv("OIDC_ISSUER_URL", issuer.URL+"/")

	hub, _ := beszelTests.NewTestHub(t.TempDir())
	defer hub.Cleanup()

	usersCollection, err := hub.FindCollectionByNameOrId("users")
	require.NoError(t, err)

	provider, exists := usersCollection.OAuth2.GetProviderConfig("oidc")
	require.True(t, exists)
	assert.Equal(t, "OIDC", provider.DisplayName)
	assert.Equal(t, "https://sso.example.com/authorize", provider.AuthURL)
	assert.Equal(t, "https://sso.example.com/token", provider.TokenURL)
	assert.Equal(t, "https://sso.example.com/userinfo", provider.UserInfoURL)
}

// An explicitly set endpoint wins over the discovered one.
func TestOIDCDiscoveryWithOverride(t *testing.T) {
	issuer := issuerServer(t)
	defer issuer.Close()

	t.Setenv("OIDC_ENABLED", "true")
	t.Setenv("OIDC_CLIENT_ID", "beszel")
	t.Setenv("OIDC_CLIENT_SECRET", "secret")
	t.Setenv("OIDC_ISSUER_URL", issuer.URL)
	t.Setenv("OIDC_AUTH_URL", "https://login.example.com/authorize")

	hub, _ := beszelTests.NewTestHub(t.TempDir())
	defer hub.Cleanup()

	usersCollection, err := hub.FindCollectionByNameOrId("users")
	require.NoError(t, err)

	provider, exists := usersCollection.OAuth2.GetProviderConfig("oidc")
	require.True(t, exists)
	assert.Equal(t, "https://login.example.com/authorize", provider.AuthURL)
	assert.Equal(t, "https://sso.example.com/token", provider.TokenURL)
}
