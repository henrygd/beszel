//go:build testing

package agent

import (
	"bytes"
	"crypto/ed25519"
	"crypto/rand"
	"crypto/rsa"
	"crypto/tls"
	"crypto/x509"
	"crypto/x509/pkix"
	"encoding/pem"
	"errors"
	"math/big"
	"net"
	"net/http"
	"net/http/httptest"
	"net/url"
	"os"
	"path/filepath"
	"strconv"
	"strings"
	"sync/atomic"
	"testing"
	"time"

	"github.com/henrygd/beszel"

	"github.com/henrygd/beszel/internal/common"

	"github.com/fxamacker/cbor/v2"
	"github.com/lxzan/gws"
	"github.com/stretchr/testify/assert"
	"github.com/stretchr/testify/require"
	"golang.org/x/crypto/ssh"
)

// TestNewWebSocketClientNoHubURL verifies that an unset HUB_URL returns the
// errNoHubURL sentinel rather than an opaque error. Callers rely on this to
// distinguish SSH-only mode -- a supported configuration in which the hub dials
// the agent -- from an actual misconfiguration.
func TestNewWebSocketClientNoHubURL(t *testing.T) {
	agent := createTestAgent(t)

	// t.Setenv registers restoration of the original value; unset afterwards so
	// GetEnv's LookupEnv reports the variable as absent rather than empty.
	t.Setenv("BESZEL_AGENT_HUB_URL", "")
	os.Unsetenv("BESZEL_AGENT_HUB_URL")
	t.Setenv("HUB_URL", "")
	os.Unsetenv("HUB_URL")
	t.Setenv("BESZEL_AGENT_TOKEN", "test-token")

	client, err := newWebSocketClient(agent)

	require.Error(t, err)
	assert.Nil(t, client)
	assert.ErrorIs(t, err, errNoHubURL)
}

// TestNewWebSocketClient tests WebSocket client creation
func TestNewWebSocketClient(t *testing.T) {
	agent := createTestAgent(t)

	testCases := []struct {
		name        string
		hubURL      string
		token       string
		expectError bool
		errorMsg    string
	}{
		{
			name:        "valid configuration",
			hubURL:      "http://localhost:8080",
			token:       "test-token-123",
			expectError: false,
		},
		{
			name:        "valid https URL",
			hubURL:      "https://hub.example.com",
			token:       "secure-token",
			expectError: false,
		},
		{
			name:        "missing hub URL",
			hubURL:      "",
			token:       "test-token",
			expectError: true,
			errorMsg:    "HUB_URL environment variable not set",
		},
		{
			name:        "malformed URL",
			hubURL:      "ht\ttp://invalid",
			token:       "test-token",
			expectError: true,
			errorMsg:    "invalid HUB_URL",
		},
		{
			name:        "URL without host",
			hubURL:      "http:/api",
			token:       "test-token",
			expectError: true,
			errorMsg:    "invalid HUB_URL",
		},
		{
			name:        "missing token",
			hubURL:      "http://localhost:8080",
			token:       "",
			expectError: true,
			errorMsg:    "must set TOKEN or TOKEN_FILE",
		},
	}

	for _, tc := range testCases {
		t.Run(tc.name, func(t *testing.T) {
			// Set up environment
			if tc.hubURL != "" {
				t.Setenv("BESZEL_AGENT_HUB_URL", tc.hubURL)
			}
			if tc.token != "" {
				t.Setenv("BESZEL_AGENT_TOKEN", tc.token)
			}

			client, err := newWebSocketClient(agent)

			if tc.expectError {
				assert.Error(t, err)
				if err != nil && tc.errorMsg != "" {
					assert.Contains(t, err.Error(), tc.errorMsg)
				}
				assert.Nil(t, client)
			} else {
				require.NoError(t, err)
				assert.NotNil(t, client)
				assert.Equal(t, agent, client.agent)
				assert.Equal(t, tc.token, client.token)
				assert.Equal(t, tc.hubURL, client.hubURL.String())
				assert.NotEmpty(t, client.fingerprint)
				assert.NotNil(t, client.hubRequest)
			}
		})
	}
}

// TestWebSocketClient_GetOptions tests WebSocket client options configuration
func TestWebSocketClient_GetOptions(t *testing.T) {
	agent := createTestAgent(t)

	testCases := []struct {
		name           string
		inputURL       string
		expectedScheme string
		expectedPath   string
	}{
		{
			name:           "http to ws conversion",
			inputURL:       "http://localhost:8080",
			expectedScheme: "ws",
			expectedPath:   "/api/beszel/agent-connect",
		},
		{
			name:           "https to wss conversion",
			inputURL:       "https://hub.example.com",
			expectedScheme: "wss",
			expectedPath:   "/api/beszel/agent-connect",
		},
		{
			name:           "wss stays wss",
			inputURL:       "wss://hub.example.com",
			expectedScheme: "wss",
			expectedPath:   "/api/beszel/agent-connect",
		},
		{
			name:           "ws stays ws",
			inputURL:       "ws://localhost:8080",
			expectedScheme: "ws",
			expectedPath:   "/api/beszel/agent-connect",
		},
		{
			name:           "existing path preservation",
			inputURL:       "http://localhost:8080/custom/path",
			expectedScheme: "ws",
			expectedPath:   "/custom/path/api/beszel/agent-connect",
		},
	}

	for _, tc := range testCases {
		t.Run(tc.name, func(t *testing.T) {
			// Set up environment
			t.Setenv("BESZEL_AGENT_HUB_URL", tc.inputURL)
			t.Setenv("BESZEL_AGENT_TOKEN", "test-token")

			client, err := newWebSocketClient(agent)
			require.NoError(t, err)

			options := client.getOptions()

			// Parse the WebSocket URL
			wsURL, err := url.Parse(options.Addr)
			require.NoError(t, err)

			assert.Equal(t, tc.expectedScheme, wsURL.Scheme)
			assert.Equal(t, tc.expectedPath, wsURL.Path)

			// Check headers
			assert.Equal(t, "test-token", options.RequestHeader.Get("X-Token"))
			assert.Equal(t, beszel.Version, options.RequestHeader.Get("X-Beszel"))
			assert.Contains(t, options.RequestHeader.Get("User-Agent"), "Mozilla/5.0")

			// Test options caching
			options2 := client.getOptions()
			assert.Same(t, options, options2, "Options should be cached")
		})
	}
}

func TestWebSocketClient_TLSVerification(t *testing.T) {
	agent := createTestAgent(t)
	serverCert, serverCertPEM := newSelfSignedServerCertificate(t)
	upgrader := gws.NewUpgrader(&gws.BuiltinEventHandler{}, nil)
	server := httptest.NewUnstartedServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		conn, err := upgrader.Upgrade(w, r)
		if err == nil {
			go conn.ReadLoop()
		}
	}))
	server.TLS = &tls.Config{Certificates: []tls.Certificate{serverCert}}
	server.StartTLS()
	t.Cleanup(server.Close)

	caCertFile := filepath.Join(t.TempDir(), "hub-ca.crt")
	require.NoError(t, os.WriteFile(caCertFile, serverCertPEM, 0600))

	newClient := func(t *testing.T, caCertFile string) *WebSocketClient {
		t.Helper()
		t.Setenv("BESZEL_AGENT_HUB_URL", server.URL)
		t.Setenv("BESZEL_AGENT_TOKEN", "test-token")
		t.Setenv("BESZEL_AGENT_CA_CERT_FILE", caCertFile)
		client, err := newWebSocketClient(agent)
		require.NoError(t, err)
		return client
	}

	t.Run("system roots are used by default", func(t *testing.T) {
		client := newClient(t, "")
		assert.Nil(t, client.getOptions().TlsConfig)
		_, _, err := gws.NewClient(&gws.BuiltinEventHandler{}, client.getOptions())
		require.Error(t, err)
	})

	t.Run("custom CA trusts self-signed certificate", func(t *testing.T) {
		systemRoots, err := x509.SystemCertPool()
		require.NoError(t, err)
		require.True(t, systemRoots.AppendCertsFromPEM(serverCertPEM))
		client := newClient(t, caCertFile)
		tlsConfig := client.getOptions().TlsConfig
		require.NotNil(t, tlsConfig)
		assert.True(t, tlsConfig.RootCAs.Equal(systemRoots))
		conn, _, err := gws.NewClient(&gws.BuiltinEventHandler{}, client.getOptions())
		require.NoError(t, err)
		require.NoError(t, conn.NetConn().Close())
	})

	t.Run("custom CA does not bypass hostname verification", func(t *testing.T) {
		client := newClient(t, caCertFile)
		client.getOptions().TlsConfig.ServerName = "wrong.example.com"
		_, _, err := gws.NewClient(&gws.BuiltinEventHandler{}, client.getOptions())
		require.Error(t, err)
	})
}

func TestWebSocketClient_NonTLSConnection(t *testing.T) {
	agent := createTestAgent(t)
	upgrader := gws.NewUpgrader(&gws.BuiltinEventHandler{}, nil)
	server := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		conn, err := upgrader.Upgrade(w, r)
		if err == nil {
			go conn.ReadLoop()
		}
	}))
	t.Cleanup(server.Close)

	t.Setenv("BESZEL_AGENT_HUB_URL", server.URL)
	t.Setenv("BESZEL_AGENT_TOKEN", "test-token")
	t.Setenv("BESZEL_AGENT_CA_CERT_FILE", "")
	client, err := newWebSocketClient(agent)
	require.NoError(t, err)
	assert.Nil(t, client.getOptions().TlsConfig)

	conn, _, err := gws.NewClient(&gws.BuiltinEventHandler{}, client.getOptions())
	require.NoError(t, err)
	require.NoError(t, conn.NetConn().Close())
}

func TestGetTLSConfigErrors(t *testing.T) {
	tempDir := t.TempDir()
	testCases := []struct {
		name       string
		path       string
		contents   []byte
		errorMatch string
	}{
		{
			name:       "missing file",
			path:       filepath.Join(tempDir, "missing.pem"),
			errorMatch: "read CA_CERT_FILE",
		},
		{
			name:       "unreadable path",
			path:       tempDir,
			errorMatch: "read CA_CERT_FILE",
		},
		{
			name:       "empty file",
			path:       filepath.Join(tempDir, "empty.pem"),
			contents:   []byte{},
			errorMatch: "does not contain any valid PEM certificates",
		},
		{
			name:       "malformed file",
			path:       filepath.Join(tempDir, "malformed.pem"),
			contents:   []byte("not a PEM certificate"),
			errorMatch: "does not contain any valid PEM certificates",
		},
	}

	for _, tc := range testCases {
		t.Run(tc.name, func(t *testing.T) {
			if tc.contents != nil {
				require.NoError(t, os.WriteFile(tc.path, tc.contents, 0600))
			}
			t.Setenv("BESZEL_AGENT_CA_CERT_FILE", tc.path)

			tlsConfig, err := getTLSConfig()
			require.Error(t, err)
			assert.Nil(t, tlsConfig)
			assert.Contains(t, err.Error(), tc.errorMatch)
			assert.Contains(t, err.Error(), strconv.Quote(tc.path))
		})
	}
}

func newSelfSignedServerCertificate(t *testing.T) (tls.Certificate, []byte) {
	t.Helper()
	privateKey, err := rsa.GenerateKey(rand.Reader, 2048)
	require.NoError(t, err)

	template := &x509.Certificate{
		SerialNumber:          big.NewInt(1),
		Subject:               pkix.Name{CommonName: "127.0.0.1"},
		NotBefore:             time.Now().Add(-time.Hour),
		NotAfter:              time.Now().Add(time.Hour),
		IPAddresses:           []net.IP{net.ParseIP("127.0.0.1")},
		KeyUsage:              x509.KeyUsageDigitalSignature | x509.KeyUsageKeyEncipherment | x509.KeyUsageCertSign,
		ExtKeyUsage:           []x509.ExtKeyUsage{x509.ExtKeyUsageServerAuth},
		BasicConstraintsValid: true,
		IsCA:                  true,
	}
	certDER, err := x509.CreateCertificate(rand.Reader, template, template, &privateKey.PublicKey, privateKey)
	require.NoError(t, err)

	certPEM := pem.EncodeToMemory(&pem.Block{Type: "CERTIFICATE", Bytes: certDER})
	keyPEM := pem.EncodeToMemory(&pem.Block{Type: "RSA PRIVATE KEY", Bytes: x509.MarshalPKCS1PrivateKey(privateKey)})
	certificate, err := tls.X509KeyPair(certPEM, keyPEM)
	require.NoError(t, err)
	return certificate, certPEM
}

// TestWebSocketClient_VerifySignature tests signature verification
func TestWebSocketClient_VerifySignature(t *testing.T) {
	agent := createTestAgent(t)

	// Generate test key pairs
	_, goodPrivKey, err := ed25519.GenerateKey(nil)
	require.NoError(t, err)
	goodPubKey, err := ssh.NewPublicKey(goodPrivKey.Public().(ed25519.PublicKey))
	require.NoError(t, err)

	_, badPrivKey, err := ed25519.GenerateKey(nil)
	require.NoError(t, err)
	badPubKey, err := ssh.NewPublicKey(badPrivKey.Public().(ed25519.PublicKey))
	require.NoError(t, err)

	// Set up environment
	t.Setenv("BESZEL_AGENT_HUB_URL", "http://localhost:8080")
	t.Setenv("BESZEL_AGENT_TOKEN", "test-token")

	client, err := newWebSocketClient(agent)
	require.NoError(t, err)

	testCases := []struct {
		name        string
		keys        []ssh.PublicKey
		token       string
		signWith    ed25519.PrivateKey
		expectError bool
	}{
		{
			name:        "valid signature with correct key",
			keys:        []ssh.PublicKey{goodPubKey},
			token:       "test-token",
			signWith:    goodPrivKey,
			expectError: false,
		},
		{
			name:        "invalid signature with wrong key",
			keys:        []ssh.PublicKey{goodPubKey},
			token:       "test-token",
			signWith:    badPrivKey,
			expectError: true,
		},
		{
			name:        "valid signature with multiple keys",
			keys:        []ssh.PublicKey{badPubKey, goodPubKey},
			token:       "test-token",
			signWith:    goodPrivKey,
			expectError: false,
		},
		{
			name:        "no valid keys",
			keys:        []ssh.PublicKey{badPubKey},
			token:       "test-token",
			signWith:    goodPrivKey,
			expectError: true,
		},
	}

	for _, tc := range testCases {
		t.Run(tc.name, func(t *testing.T) {
			// Set up agent with test keys
			agent.keys = tc.keys
			client.token = tc.token

			// Create signature
			signature := ed25519.Sign(tc.signWith, []byte(tc.token))

			err := client.verifySignature(signature)

			if tc.expectError {
				assert.Error(t, err)
				assert.Contains(t, err.Error(), "invalid signature")
			} else {
				assert.NoError(t, err)
			}
		})
	}
}

// TestWebSocketClient_HandleHubRequest tests hub request routing (basic verification logic)
func TestWebSocketClient_HandleHubRequest(t *testing.T) {
	agent := createTestAgent(t)

	// Set up environment
	t.Setenv("BESZEL_AGENT_HUB_URL", "http://localhost:8080")
	t.Setenv("BESZEL_AGENT_TOKEN", "test-token")

	client, err := newWebSocketClient(agent)
	require.NoError(t, err)

	testCases := []struct {
		name        string
		action      common.WebSocketAction
		hubVerified bool
		expectError bool
		errorMsg    string
	}{
		{
			name:        "CheckFingerprint without verification",
			action:      common.CheckFingerprint,
			hubVerified: false,
			expectError: false, // CheckFingerprint is allowed without verification
		},
		{
			name:        "GetData without verification",
			action:      common.GetData,
			hubVerified: false,
			expectError: true,
			errorMsg:    "hub not verified",
		},
	}

	for _, tc := range testCases {
		t.Run(tc.name, func(t *testing.T) {
			client.hubVerified = tc.hubVerified

			// Create minimal request
			hubRequest := &common.HubRequest[cbor.RawMessage]{
				Action: tc.action,
				Data:   cbor.RawMessage{},
			}

			err := client.handleHubRequest(hubRequest, nil, nil)

			if tc.expectError {
				assert.Error(t, err)
				if tc.errorMsg != "" {
					assert.Contains(t, err.Error(), tc.errorMsg)
				}
			} else {
				// For CheckFingerprint, we expect a decode error since we're not providing valid data,
				// but it shouldn't be the "hub not verified" error
				if err != nil && tc.errorMsg != "" {
					assert.NotContains(t, err.Error(), tc.errorMsg)
				}
			}
		})
	}
}

type messageRecorder struct {
	gws.BuiltinEventHandler
	messages chan []byte
}

func (r *messageRecorder) OnMessage(_ *gws.Conn, message *gws.Message) {
	defer message.Close()
	r.messages <- bytes.Clone(message.Bytes())
}

// TestWebSocketClient_HandlerErrorResponse verifies that handler errors are sent
// to verified hubs, but not to unverified hubs or for requests without an ID.
func TestWebSocketClient_HandlerErrorResponse(t *testing.T) {
	agent := createTestAgent(t)
	agent.proxmoxManager = nil
	t.Setenv("BESZEL_AGENT_HUB_URL", "http://localhost:8080")
	t.Setenv("BESZEL_AGENT_TOKEN", "test-token")
	client, err := newWebSocketClient(agent)
	require.NoError(t, err)

	recorder := &messageRecorder{messages: make(chan []byte, 3)}
	upgrader := gws.NewUpgrader(recorder, nil)
	server := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		if conn, err := upgrader.Upgrade(w, r); err == nil {
			conn.ReadLoop()
		}
	}))
	defer server.Close()
	conn, _, err := gws.NewClient(&gws.BuiltinEventHandler{}, &gws.ClientOption{Addr: "ws" + strings.TrimPrefix(server.URL, "http")})
	require.NoError(t, err)
	defer conn.NetConn().Close()

	request := &common.HubRequest[cbor.RawMessage]{Action: common.GetProxmoxGuestDetails}
	unverifiedID, verifiedID := uint32(1), uint32(2)
	require.Error(t, client.handleHubRequest(request, &unverifiedID, conn))
	client.hubVerified = true
	require.ErrorIs(t, client.handleHubRequest(request, nil, conn), errors.ErrUnsupported)
	require.ErrorIs(t, client.handleHubRequest(request, &verifiedID, conn), errors.ErrUnsupported)

	// messages arrive in order, so the first must be for the last request
	select {
	case message := <-recorder.messages:
		var response common.AgentResponse
		require.NoError(t, cbor.Unmarshal(message, &response))
		require.NotNil(t, response.Id)
		assert.Equal(t, verifiedID, *response.Id)
		assert.Equal(t, errors.ErrUnsupported.Error(), response.Error)
	case <-time.After(5 * time.Second):
		t.Fatal("no error response")
	}
	assert.Empty(t, recorder.messages)
}

// TestWebSocketClient_GetUserAgent tests user agent generation
func TestGetUserAgent(t *testing.T) {
	// Run multiple times to check both variants
	userAgents := make(map[string]bool)

	for range 20 {
		ua := getUserAgent()
		userAgents[ua] = true

		// Check that it's a valid Mozilla user agent
		assert.Contains(t, ua, "Mozilla/5.0")
		assert.Contains(t, ua, "AppleWebKit/537.36")
		assert.Contains(t, ua, "Chrome/124.0.0.0")
		assert.Contains(t, ua, "Safari/537.36")

		// Should contain either Windows or Mac
		isWindows := strings.Contains(ua, "Windows NT 11.0")
		isMac := strings.Contains(ua, "Macintosh; Intel Mac OS X 14_0_0")
		assert.True(t, isWindows || isMac, "User agent should contain either Windows or Mac identifier")
	}

	// With enough iterations, we should see both variants
	// though this might occasionally fail
	if len(userAgents) == 1 {
		t.Log("Note: Only one user agent variant was generated in this test run")
	}
}

// TestWebSocketClient_Close tests connection closing
func TestWebSocketClient_Close(t *testing.T) {
	agent := createTestAgent(t)

	t.Setenv("BESZEL_AGENT_HUB_URL", "http://localhost:8080")
	t.Setenv("BESZEL_AGENT_TOKEN", "test-token")

	client, err := newWebSocketClient(agent)
	require.NoError(t, err)

	// Test closing with nil connection (should not panic)
	assert.NotPanics(t, func() {
		client.Close()
	})
}

func TestWebSocketClient_IgnoresStaleClose(t *testing.T) {
	agent := createTestAgent(t)
	agent.connectionManager.eventChan = make(chan ConnectionEvent, 1)
	current := &gws.Conn{}
	client := &WebSocketClient{agent: agent, Conn: current, hubVerified: true}

	client.OnClose(&gws.Conn{}, nil)
	assert.Same(t, current, client.getConn())
	assert.True(t, client.hubVerified)
	assert.Empty(t, agent.connectionManager.eventChan)
}

// TestWebSocketClient_ConnectRateLimit tests connection rate limiting
func TestWebSocketClient_ConnectRateLimit(t *testing.T) {
	agent := createTestAgent(t)

	t.Setenv("BESZEL_AGENT_HUB_URL", "http://localhost:8080")
	t.Setenv("BESZEL_AGENT_TOKEN", "test-token")

	client, err := newWebSocketClient(agent)
	require.NoError(t, err)

	// Set recent connection attempt
	client.lastConnectAttempt = time.Now()

	// Test that connection fails quickly due to rate limiting
	// This won't actually connect but should fail fast
	err = client.Connect()
	assert.Error(t, err, "Connection should fail but not hang")
}

// TestGetToken tests the getToken function with various scenarios
func TestGetToken(t *testing.T) {
	t.Run("token from TOKEN environment variable", func(t *testing.T) {
		// Set TOKEN env var
		expectedToken := "test-token-from-env"
		t.Setenv("TOKEN", expectedToken)

		token, err := getToken()
		assert.NoError(t, err)
		assert.Equal(t, expectedToken, token)
	})

	t.Run("token from BESZEL_AGENT_TOKEN environment variable", func(t *testing.T) {
		// Set BESZEL_AGENT_TOKEN env var (should take precedence)
		expectedToken := "test-token-from-beszel-env"
		t.Setenv("BESZEL_AGENT_TOKEN", expectedToken)

		token, err := getToken()
		assert.NoError(t, err)
		assert.Equal(t, expectedToken, token)
	})

	t.Run("token from TOKEN_FILE", func(t *testing.T) {
		// Create a temporary token file
		expectedToken := "test-token-from-file"
		tokenFile, err := os.CreateTemp("", "token-test-*.txt")
		require.NoError(t, err)
		defer os.Remove(tokenFile.Name())

		_, err = tokenFile.WriteString(expectedToken)
		require.NoError(t, err)
		tokenFile.Close()

		// Set TOKEN_FILE env var
		t.Setenv("TOKEN_FILE", tokenFile.Name())

		token, err := getToken()
		assert.NoError(t, err)
		assert.Equal(t, expectedToken, token)
	})

	t.Run("TOKEN_FILE with surrounding blank lines and comments", func(t *testing.T) {
		expectedToken := "test-token-with-noise"
		tokenFile := filepath.Join(t.TempDir(), "token")
		require.NoError(t, os.WriteFile(tokenFile, []byte("# hub token\n\n"+expectedToken+"\n\n"), 0o600))

		t.Setenv("TOKEN_FILE", tokenFile)

		token, err := getToken()
		assert.NoError(t, err)
		assert.Equal(t, expectedToken, token)
	})

	t.Run("TOKEN_FILE with multiple tokens is rejected", func(t *testing.T) {
		tokenFile := filepath.Join(t.TempDir(), "token")
		require.NoError(t, os.WriteFile(tokenFile, []byte("11111111-1111-1111-1111-111111111111\n22222222-2222-2222-2222-222222222222\n"), 0o600))

		t.Setenv("TOKEN_FILE", tokenFile)

		token, err := getToken()
		require.Error(t, err)
		assert.Empty(t, token)
		assert.Contains(t, err.Error(), "must contain a single token")
	})

	t.Run("TOKEN_FILE holding only comments behaves like an empty file", func(t *testing.T) {
		tokenFile := filepath.Join(t.TempDir(), "token")
		require.NoError(t, os.WriteFile(tokenFile, []byte("\n# only a comment\n"), 0o600))

		t.Setenv("TOKEN_FILE", tokenFile)

		token, err := getToken()
		assert.NoError(t, err)
		assert.Equal(t, "", token)
	})

	t.Run("token from BESZEL_AGENT_TOKEN_FILE", func(t *testing.T) {
		// Create a temporary token file
		expectedToken := "test-token-from-beszel-file"
		tokenFile, err := os.CreateTemp("", "token-test-*.txt")
		require.NoError(t, err)
		defer os.Remove(tokenFile.Name())

		_, err = tokenFile.WriteString(expectedToken)
		require.NoError(t, err)
		tokenFile.Close()

		// Set BESZEL_AGENT_TOKEN_FILE env var (should take precedence)
		t.Setenv("BESZEL_AGENT_TOKEN_FILE", tokenFile.Name())

		token, err := getToken()
		assert.NoError(t, err)
		assert.Equal(t, expectedToken, token)
	})

	t.Run("TOKEN takes precedence over TOKEN_FILE", func(t *testing.T) {
		// Create a temporary token file
		fileToken := "token-from-file"
		tokenFile, err := os.CreateTemp("", "token-test-*.txt")
		require.NoError(t, err)
		defer os.Remove(tokenFile.Name())

		_, err = tokenFile.WriteString(fileToken)
		require.NoError(t, err)
		tokenFile.Close()

		// Set both TOKEN and TOKEN_FILE
		envToken := "token-from-env"
		t.Setenv("TOKEN", envToken)
		t.Setenv("TOKEN_FILE", tokenFile.Name())

		token, err := getToken()
		assert.NoError(t, err)
		assert.Equal(t, envToken, token, "TOKEN should take precedence over TOKEN_FILE")
	})

	t.Run("error when neither TOKEN nor TOKEN_FILE is set", func(t *testing.T) {
		t.Setenv("BESZEL_AGENT_TOKEN", "")
		t.Setenv("TOKEN", "")
		t.Setenv("BESZEL_AGENT_TOKEN_FILE", "")
		t.Setenv("TOKEN_FILE", "")

		token, err := getToken()
		assert.Error(t, err)
		assert.Equal(t, "", token)
		assert.Contains(t, err.Error(), "must set TOKEN or TOKEN_FILE")
	})

	t.Run("error when TOKEN_FILE points to non-existent file", func(t *testing.T) {
		// Set TOKEN_FILE to a non-existent file
		t.Setenv("TOKEN_FILE", filepath.Join(t.TempDir(), "missing.txt"))

		token, err := getToken()
		assert.Error(t, err)
		assert.Equal(t, "", token)
		assert.ErrorIs(t, err, os.ErrNotExist)
	})

	t.Run("handles empty token file", func(t *testing.T) {
		// Create an empty token file
		tokenFile, err := os.CreateTemp("", "token-test-*.txt")
		require.NoError(t, err)
		defer os.Remove(tokenFile.Name())
		tokenFile.Close()

		// Set TOKEN_FILE env var
		t.Setenv("TOKEN_FILE", tokenFile.Name())

		token, err := getToken()
		assert.NoError(t, err)
		assert.Equal(t, "", token, "Empty file should return empty string")
	})

	t.Run("strips whitespace from TOKEN_FILE", func(t *testing.T) {
		tokenWithWhitespace := "  test-token-with-whitespace  \n\t"
		expectedToken := "test-token-with-whitespace"
		tokenFile, err := os.CreateTemp("", "token-test-*.txt")
		require.NoError(t, err)
		defer os.Remove(tokenFile.Name())

		_, err = tokenFile.WriteString(tokenWithWhitespace)
		require.NoError(t, err)
		tokenFile.Close()

		t.Setenv("TOKEN_FILE", tokenFile.Name())

		token, err := getToken()
		assert.NoError(t, err)
		assert.Equal(t, expectedToken, token, "Whitespace should be stripped from token file content")
	})
}

func TestWebSocketDeadlineCoversSlowCollection(t *testing.T) {
	const minimumDeadline = 120 * time.Second

	if wsDeadline < minimumDeadline {
		t.Fatalf("WebSocket deadline %s is shorter than the slow-collection window of %s", wsDeadline, minimumDeadline)
	}
}

// countingPingHandler is a test WebSocket handler that counts inbound pings and
// answers them like gws's default handler does.
type countingPingHandler struct {
	gws.BuiltinEventHandler
	pings atomic.Int32
}

func (h *countingPingHandler) OnPing(conn *gws.Conn, payload []byte) {
	h.pings.Add(1)
	h.BuiltinEventHandler.OnPing(conn, payload)
}

// newTestWSUpstream returns a test WebSocket server that upgrades with handler
// and the agent client configured to dial it.
func newTestWSUpstream(t *testing.T, handler gws.Event) (*WebSocketClient, *httptest.Server) {
	t.Helper()
	agent := createTestAgent(t)
	upgrader := gws.NewUpgrader(handler, nil)
	server := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		conn, err := upgrader.Upgrade(w, r)
		if err == nil {
			go conn.ReadLoop()
		}
	}))
	t.Cleanup(server.Close)

	t.Setenv("BESZEL_AGENT_HUB_URL", server.URL)
	t.Setenv("BESZEL_AGENT_TOKEN", "test-token")
	client, err := newWebSocketClient(agent)
	require.NoError(t, err)
	// httptest.Server.Close does not close hijacked WebSocket connections, so
	// without this the client's socket, read loop, and heartbeat goroutine
	// outlive every test that uses this helper.
	t.Cleanup(client.Close)
	return client, server
}

// TestWebSocketClient_InboundStaleTracking covers the wall-clock liveness audit
// backing the heartbeat.
func TestWebSocketClient_InboundStaleTracking(t *testing.T) {
	client, _ := newTestWSUpstream(t, &gws.BuiltinEventHandler{})

	// A connection that never produced a frame is stale.
	assert.True(t, client.inboundStale())

	// A freshly marked connection is not stale.
	client.markInbound()
	assert.False(t, client.inboundStale())

	// Silence longer than the staleness bound - e.g. a socket that survived a
	// laptop lid close without ever erroring - must be reported stale. The
	// timestamp is wall-clock, so time spent suspended counts.
	client.lastInbound.Store(time.Now().Add(-wsStaleAfter - time.Second).UnixNano())
	assert.True(t, client.inboundStale())
}

// TestWebSocketClient_HeartbeatClosesStaleConn reproduces issue #2162: a
// connection that is open but has produced no inbound traffic for longer than
// wsStaleAfter - the post-Modern-Standby state, where the socket deadline never
// surfaced an error - must be closed by the heartbeat so the connection
// manager's disconnect/reconnect path runs.
func TestWebSocketClient_HeartbeatClosesStaleConn(t *testing.T) {
	client, _ := newTestWSUpstream(t, &gws.BuiltinEventHandler{})
	agent := client.agent
	agent.connectionManager.eventChan = make(chan ConnectionEvent, 2)

	// Drive the upgrade directly instead of Connect so the test controls the
	// heartbeat; Connect would start its own wsHeartbeatInterval-paced loop.
	conn, _, err := gws.NewClient(client, client.getOptions())
	require.NoError(t, err)
	client.connMu.Lock()
	client.Conn = conn
	client.connMu.Unlock()
	go conn.ReadLoop()

	// ReadLoop's OnOpen marks the connection live; wait for it so it cannot
	// overwrite the stale timestamp seeded below.
	require.Eventually(t, func() bool { return client.lastInbound.Load() != 0 },
		2*time.Second, 5*time.Millisecond, "OnOpen should mark the connection live")

	// Simulate post-resume state: the socket is still open but the last inbound
	// frame predates the suspend gap.
	client.lastInbound.Store(time.Now().Add(-wsStaleAfter - time.Minute).UnixNano())

	done := make(chan struct{})
	t.Cleanup(func() { close(done) })
	go client.heartbeatLoop(conn, done, 10*time.Millisecond)

	select {
	case event := <-agent.connectionManager.eventChan:
		assert.Equal(t, WebSocketDisconnect, event)
	case <-time.After(5 * time.Second):
		t.Fatalf("heartbeat did not force a disconnect on a stale connection (stale=%v connNil=%v lastInboundDelta=%v)",
			client.inboundStale(), client.getConn() == nil,
			time.Duration(time.Now().UnixNano()-client.lastInbound.Load()))
	}
	assert.Eventually(t, func() bool { return client.getConn() == nil },
		2*time.Second, 10*time.Millisecond, "closed connection should be released")
}

// TestWebSocketClient_HeartbeatPingsKeepConnAlive verifies the heartbeat sends
// real pings and that the hub's pongs keep marking the connection live, so a
// healthy connection is never declared stale.
func TestWebSocketClient_HeartbeatPingsKeepConnAlive(t *testing.T) {
	handler := &countingPingHandler{}
	client, _ := newTestWSUpstream(t, handler)
	agent := client.agent
	agent.connectionManager.eventChan = make(chan ConnectionEvent, 2)

	require.NoError(t, client.Connect())
	conn := client.getConn()
	require.NotNil(t, conn)

	// Connect must bind a heartbeat to the connection's session storage;
	// startHeartbeat replaces it with a test-paced one.
	_, bound := conn.Session().Load(wsHeartbeatSessionKey)
	require.True(t, bound, "Connect should bind a heartbeat to the connection")
	client.startHeartbeat(conn, 15*time.Millisecond)

	inboundBefore := client.lastInbound.Load()
	require.Eventually(t, func() bool { return handler.pings.Load() >= 3 },
		2*time.Second, 5*time.Millisecond, "heartbeat should ping the hub")
	assert.NotNil(t, client.getConn(), "healthy connection must stay open")
	assert.False(t, client.inboundStale(), "pong replies should refresh inbound liveness")
	// Connect initializes the liveness timestamp, so inboundStale alone would
	// pass even if pongs never refreshed it: assert it actually advanced.
	assert.Greater(t, client.lastInbound.Load(), inboundBefore,
		"pong replies must advance inbound liveness, not just the initial connection timestamp")
	assert.Empty(t, agent.connectionManager.eventChan)
}

// TestWebSocketClient_CloseStopsHeartbeat verifies that closing the connection
// stops its session-bound heartbeat so no pings continue on a dead connection.
func TestWebSocketClient_CloseStopsHeartbeat(t *testing.T) {
	handler := &countingPingHandler{}
	client, _ := newTestWSUpstream(t, handler)
	agent := client.agent
	agent.connectionManager.eventChan = make(chan ConnectionEvent, 2)

	require.NoError(t, client.Connect())
	conn := client.getConn()
	require.NotNil(t, conn)
	client.startHeartbeat(conn, 15*time.Millisecond)

	require.Eventually(t, func() bool { return handler.pings.Load() >= 1 },
		2*time.Second, 5*time.Millisecond, "heartbeat should ping before close")

	client.Close()
	pingsAfterClose := handler.pings.Load()
	time.Sleep(60 * time.Millisecond)

	assert.LessOrEqual(t, handler.pings.Load(), pingsAfterClose+1,
		"no heartbeat pings should be sent after Close")
	assert.Nil(t, client.getConn())
}

// TestGetHubHeaders covers HUB_HEADERS parsing
func TestGetHubHeaders(t *testing.T) {
	testCases := []struct {
		name    string
		raw     string
		want    http.Header
		wantErr bool
	}{
		{
			name: "unset",
			raw:  "",
			want: nil,
		},
		{
			name: "two pairs with whitespace and trailing comma",
			raw:  "  CF-Access-Client-Id:abc.access ,   CF-Access-Client-Secret:   def456  ,",
			want: http.Header{
				"Cf-Access-Client-Id":     []string{"abc.access"},
				"Cf-Access-Client-Secret": []string{"def456"},
			},
		},
		{
			name: "written across lines",
			raw:  "X-One: 1,\nX-Two: 2\n",
			want: http.Header{"X-One": []string{"1"}, "X-Two": []string{"2"}},
		},
		{
			name: "value may contain colons and equals",
			raw:  "Authorization: Bearer a=b:c",
			want: http.Header{"Authorization": []string{"Bearer a=b:c"}},
		},
		{
			name: "empty value",
			raw:  "X-Empty:",
			want: http.Header{"X-Empty": []string{""}},
		},
		{
			name: "repeated name adds value",
			raw:  "X-Multi: one, X-Multi: two",
			want: http.Header{"X-Multi": []string{"one", "two"}},
		},
		{
			name:    "second pair missing colon",
			raw:     "X-One: 1, oops",
			wantErr: true,
		},
		{
			name:    "invalid header name",
			raw:     "Bad Header: value",
			wantErr: true,
		},
		{
			name:    "invalid header value",
			raw:     "X-Bad: va\x7flue",
			wantErr: true,
		},
	}

	for _, tc := range testCases {
		t.Run(tc.name, func(t *testing.T) {
			t.Setenv("BESZEL_AGENT_HUB_HEADERS", tc.raw)
			headers, err := getHubHeaders()
			if tc.wantErr {
				require.Error(t, err)
				assert.ErrorIs(t, err, errInvalidHubHeaders)
				assert.Nil(t, headers)
				return
			}
			require.NoError(t, err)
			assert.Equal(t, tc.want, headers)
		})
	}
}

// TestGetHubHeadersErrorOmitsValues verifies that parse errors do not leak
// header values, which are often secrets
func TestGetHubHeadersErrorOmitsValues(t *testing.T) {
	const secret = "super-secret-value"
	for _, raw := range []string{
		"CF-Access-Client-Secret: " + secret + "\x7f",
		"Bad Name: " + secret,
		secret,
	} {
		t.Setenv("BESZEL_AGENT_HUB_HEADERS", raw)
		_, err := getHubHeaders()
		require.ErrorIs(t, err, errInvalidHubHeaders)
		assert.NotContains(t, err.Error(), secret)
	}
}

// TestWebSocketClient_GetOptionsHubHeaders verifies that
// HUB_HEADERS values reach the handshake, and user supplied X-BESZEL values are ignored
func TestWebSocketClient_GetOptionsHubHeaders(t *testing.T) {
	agent := createTestAgent(t)
	t.Setenv("BESZEL_AGENT_HUB_URL", "http://localhost:8080")
	t.Setenv("BESZEL_AGENT_TOKEN", "test-token")
	t.Setenv("BESZEL_AGENT_HUB_HEADERS",
		"CF-Access-Client-Id: abc.access, User-Agent: curl/8.0, x-token: hijack, X-BESZEL: 0.0.1")

	client, err := newWebSocketClient(agent)
	require.NoError(t, err)

	header := client.getOptions().RequestHeader
	assert.Equal(t, "abc.access", header.Get("Cf-Access-Client-Id"))
	assert.Equal(t, "curl/8.0", header.Get("User-Agent"))
	assert.Equal(t, "test-token", header.Get("X-Token"))
	assert.Equal(t, beszel.Version, header.Get("X-Beszel"))
}

// TestNewWebSocketClientInvalidHubHeaders verifies that a malformed
// HUB_HEADERS value fails client creation
func TestNewWebSocketClientInvalidHubHeaders(t *testing.T) {
	agent := createTestAgent(t)
	t.Setenv("BESZEL_AGENT_HUB_URL", "http://localhost:8080")
	t.Setenv("BESZEL_AGENT_TOKEN", "test-token")
	t.Setenv("BESZEL_AGENT_HUB_HEADERS", "malfored-header")

	client, err := newWebSocketClient(agent)

	require.Error(t, err)
	assert.Nil(t, client)
	assert.ErrorIs(t, err, errInvalidHubHeaders)
}
