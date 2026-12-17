//go:build testing

package hub_test

import (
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
