package hub

import (
	"encoding/json"
	"fmt"
	"net/http"
	"slices"
	"strings"
	"time"

	"ganigeorgiev.com/pocketbase/pocketbase/core"
	"github.com/henrygd/beszel/internal/hub/utils"
)

// configureOIDC declaratively configures a generic OIDC provider on the users
// collection from environment variables, so SSO can be provisioned by
// infrastructure-as-code without any UI or superuser-API steps. It is a no-op
// unless OIDC_ENABLED=true, and is idempotent: re-applied on every startup, so a
// rotated secret or a changed endpoint is picked up automatically.
//
//	OIDC_ENABLED        "true" to enable
//	OIDC_CLIENT_ID      OAuth client id
//	OIDC_CLIENT_SECRET  OAuth client secret
//	OIDC_AUTH_URL       authorization endpoint
//	OIDC_TOKEN_URL      token endpoint
//	OIDC_USERINFO_URL   userinfo endpoint
//	OIDC_ISSUER_URL     issuer base URL; any endpoint not set explicitly above
//	                    is read from its discovery document
//	OIDC_DISPLAY_NAME   login button label (default "OIDC")
//	OIDC_PKCE           "false" to disable PKCE (enabled by default)
//
// The provider is registered under PocketBase's generic "oidc" key, which
// requests the openid/email/profile scopes. Auto user creation and disabling
// password login are controlled by the existing USER_CREATION /
// DISABLE_PASSWORD_AUTH env vars handled in setCollectionAuthSettings.
func configureOIDC(users *core.Collection) error {
	if enabled, _ := utils.GetEnv("OIDC_ENABLED"); enabled != "true" {
		return nil
	}

	clientID, _ := utils.GetEnv("OIDC_CLIENT_ID")
	clientSecret, _ := utils.GetEnv("OIDC_CLIENT_SECRET")
	authURL, _ := utils.GetEnv("OIDC_AUTH_URL")
	tokenURL, _ := utils.GetEnv("OIDC_TOKEN_URL")
	userInfoURL, _ := utils.GetEnv("OIDC_USERINFO_URL")
	if clientID == "" || clientSecret == "" {
		return fmt.Errorf("hub: OIDC_ENABLED=true requires OIDC_CLIENT_ID and OIDC_CLIENT_SECRET")
	}

	// fill in any endpoint not set explicitly from the issuer's discovery document
	if authURL == "" || tokenURL == "" || userInfoURL == "" {
		issuer, _ := utils.GetEnv("OIDC_ISSUER_URL")
		if issuer == "" {
			return fmt.Errorf("hub: OIDC_ENABLED=true requires OIDC_ISSUER_URL, or OIDC_AUTH_URL, OIDC_TOKEN_URL and OIDC_USERINFO_URL")
		}
		discovered, err := discoverOIDC(issuer)
		if err != nil {
			return fmt.Errorf("hub: OIDC discovery failed: %w", err)
		}
		if authURL == "" {
			authURL = discovered.AuthorizationEndpoint
		}
		if tokenURL == "" {
			tokenURL = discovered.TokenEndpoint
		}
		if userInfoURL == "" {
			userInfoURL = discovered.UserinfoEndpoint
		}
	}

	displayName, ok := utils.GetEnv("OIDC_DISPLAY_NAME")
	if !ok || displayName == "" {
		displayName = "OIDC"
	}

	pkce := true
	if v, _ := utils.GetEnv("OIDC_PKCE"); v == "false" {
		pkce = false
	}

	provider := core.OAuth2ProviderConfig{
		Name:         "oidc",
		DisplayName:  displayName,
		ClientId:     clientID,
		ClientSecret: clientSecret,
		AuthURL:      authURL,
		TokenURL:     tokenURL,
		UserInfoURL:  userInfoURL,
		PKCE:         &pkce,
	}

	// replace the managed provider, leaving any UI-configured ones untouched
	users.OAuth2.Enabled = true
	i := slices.IndexFunc(users.OAuth2.Providers, func(p core.OAuth2ProviderConfig) bool {
		return p.Name == provider.Name
	})
	if i >= 0 {
		users.OAuth2.Providers[i] = provider
	} else {
		users.OAuth2.Providers = append(users.OAuth2.Providers, provider)
	}
	return nil
}

// oidcDiscoveryDoc is the subset of an issuer's OpenID Connect discovery
// document that Beszel needs.
type oidcDiscoveryDoc struct {
	AuthorizationEndpoint string `json:"authorization_endpoint"`
	TokenEndpoint         string `json:"token_endpoint"`
	UserinfoEndpoint      string `json:"userinfo_endpoint"`
}

// discoverOIDC fetches the issuer's OpenID Connect discovery document. The
// default HTTP client honors SSL_CERT_FILE, so an issuer served behind a
// private CA works.
func discoverOIDC(issuer string) (*oidcDiscoveryDoc, error) {
	endpoint := strings.TrimRight(issuer, "/") + "/.well-known/openid-configuration"
	client := &http.Client{Timeout: 10 * time.Second}
	resp, err := client.Get(endpoint)
	if err != nil {
		return nil, err
	}
	defer resp.Body.Close()
	if resp.StatusCode != http.StatusOK {
		return nil, fmt.Errorf("discovery %s returned status %d", endpoint, resp.StatusCode)
	}
	doc := &oidcDiscoveryDoc{}
	if err := json.NewDecoder(resp.Body).Decode(doc); err != nil {
		return nil, err
	}
	if doc.AuthorizationEndpoint == "" || doc.TokenEndpoint == "" || doc.UserinfoEndpoint == "" {
		return nil, fmt.Errorf("discovery %s missing required endpoints", endpoint)
	}
	return doc, nil
}
